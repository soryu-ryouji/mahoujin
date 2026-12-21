package store

import (
	"database/sql"
	"fmt"
	"time"

	_ "modernc.org/sqlite"
)

type Store struct {
	db *sql.DB
}

func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`PRAGMA journal_mode = WAL; PRAGMA foreign_keys = ON; PRAGMA busy_timeout = 5000;`); err != nil {
		db.Close()
		return nil, fmt.Errorf("configure database: %w", err)
	}
	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error {
	return s.db.Close()
}

func (s *Store) migrate() error {
	_, err := s.db.Exec(`
CREATE TABLE IF NOT EXISTS nodes (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    provider TEXT NOT NULL,
    base_url TEXT NOT NULL,
    host_id TEXT NOT NULL,
    pipelines_json TEXT NOT NULL,
    discovered_pipelines_json TEXT NOT NULL DEFAULT '[]',
    auto_pipelines INTEGER NOT NULL DEFAULT 0,
    last_discovery_attempt_at TEXT,
    last_discovered_at TEXT,
    discovery_error TEXT NOT NULL DEFAULT '',
    enabled INTEGER NOT NULL,
    blocked INTEGER NOT NULL DEFAULT 0,
    health TEXT NOT NULL,
    status_message TEXT NOT NULL DEFAULT '',
    last_checked_at TEXT,
    last_assigned_at TEXT,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS host_blocks (
    host_id TEXT PRIMARY KEY,
    job_id TEXT NOT NULL,
    reason TEXT NOT NULL,
    created_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS pipelines (
    name TEXT PRIMARY KEY,
    kind TEXT NOT NULL,
    provider TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    config_json TEXT NOT NULL,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS jobs (
    id TEXT PRIMARY KEY,
    idempotency_key TEXT NOT NULL UNIQUE,
    pipeline_name TEXT NOT NULL,
    kind TEXT NOT NULL,
    provider TEXT NOT NULL,
    input_json TEXT NOT NULL,
    status TEXT NOT NULL,
    attempt INTEGER NOT NULL,
    max_attempts INTEGER NOT NULL,
    node_id TEXT NOT NULL DEFAULT '',
    host_id TEXT NOT NULL DEFAULT '',
    remote_job_id TEXT NOT NULL DEFAULT '',
    error TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    started_at TEXT,
    finished_at TEXT
);
CREATE INDEX IF NOT EXISTS jobs_created_at_idx ON jobs(created_at DESC);
CREATE INDEX IF NOT EXISTS jobs_status_idx ON jobs(status);
CREATE UNIQUE INDEX IF NOT EXISTS jobs_one_running_per_host_idx
    ON jobs(host_id) WHERE status = 'running' AND host_id <> '';
CREATE TABLE IF NOT EXISTS artifacts (
    id TEXT PRIMARY KEY,
    job_id TEXT NOT NULL REFERENCES jobs(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    media_type TEXT NOT NULL,
    size INTEGER NOT NULL,
    storage_path TEXT NOT NULL,
    created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS artifacts_job_id_idx ON artifacts(job_id);
`)
	if err != nil {
		return fmt.Errorf("migrate database: %w", err)
	}
	if err := s.ensureColumn("nodes", "blocked", `ALTER TABLE nodes ADD COLUMN blocked INTEGER NOT NULL DEFAULT 0`); err != nil {
		return fmt.Errorf("migrate node host locks: %w", err)
	}
	for _, column := range []struct{ name, statement string }{
		{"client_id", `ALTER TABLE nodes ADD COLUMN client_id TEXT NOT NULL DEFAULT ''`},
		{"resource_id", `ALTER TABLE nodes ADD COLUMN resource_id TEXT NOT NULL DEFAULT ''`},
		{"agent_url", `ALTER TABLE nodes ADD COLUMN agent_url TEXT NOT NULL DEFAULT ''`},
		{"local_url", `ALTER TABLE nodes ADD COLUMN local_url TEXT NOT NULL DEFAULT ''`},
		{"last_heartbeat_at", `ALTER TABLE nodes ADD COLUMN last_heartbeat_at TEXT`},
		{"discovered_pipelines_json", `ALTER TABLE nodes ADD COLUMN discovered_pipelines_json TEXT NOT NULL DEFAULT '[]'`},
		{"auto_pipelines", `ALTER TABLE nodes ADD COLUMN auto_pipelines INTEGER NOT NULL DEFAULT 0`},
		{"last_discovery_attempt_at", `ALTER TABLE nodes ADD COLUMN last_discovery_attempt_at TEXT`},
		{"last_discovered_at", `ALTER TABLE nodes ADD COLUMN last_discovered_at TEXT`},
		{"discovery_error", `ALTER TABLE nodes ADD COLUMN discovery_error TEXT NOT NULL DEFAULT ''`},
	} {
		if err := s.ensureColumn("nodes", column.name, column.statement); err != nil {
			return fmt.Errorf("migrate node resource column %s: %w", column.name, err)
		}
	}
	if err := s.retireLegacyNodes(); err != nil {
		return fmt.Errorf("retire legacy nodes: %w", err)
	}
	return nil
}

func (s *Store) ensureColumn(table, column, statement string) error {
	rows, err := s.db.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		return err
	}
	found := false
	for rows.Next() {
		var sequence int
		var name, columnType string
		var notNull, primaryKey int
		var defaultValue any
		if err := rows.Scan(&sequence, &name, &columnType, &notNull, &defaultValue, &primaryKey); err != nil {
			rows.Close()
			return err
		}
		if name == column {
			found = true
		}
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if found {
		return nil
	}
	_, err = s.db.Exec(statement)
	return err
}

// Check before scheduler recovery: an old remote job must never be marked as
// failed locally just because its provider is no longer installed.
func (s *Store) retireLegacyNodes() error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var id, status string
	err = tx.QueryRow(`SELECT id, status FROM jobs WHERE provider = 'yue2' AND status IN ('queued', 'running') LIMIT 1`).Scan(&id, &status)
	if err == nil {
		return fmt.Errorf("YuE2 任务 %s 仍为 %s，无法升级；请先使用过渡版本 1b36418 处理存量任务并核实远端队列", id, status)
	}
	if err != sql.ErrNoRows {
		return err
	}
	// Remove stale registrations only, never pipelines, jobs or host_blocks.
	if _, err := tx.Exec(`DELETE FROM nodes WHERE (client_id = '' OR provider = 'yue2') AND NOT EXISTS
(SELECT 1 FROM jobs WHERE jobs.node_id = nodes.id AND jobs.status = 'running')`); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE nodes SET enabled = 0, health = 'offline',
status_message = '旧版手工节点已停用：生成资源改由 mahoujin-client 配置并上报', updated_at = ?
WHERE client_id = ''`, formatTime(time.Now())); err != nil {
		return err
	}
	return tx.Commit()
}

var timeFormat = time.RFC3339Nano

func formatTime(value time.Time) string {
	return value.UTC().Format(timeFormat)
}

func parseTime(value string) time.Time {
	parsed, _ := time.Parse(timeFormat, value)
	return parsed
}

func nullableTime(value *time.Time) any {
	if value == nil {
		return nil
	}
	return formatTime(*value)
}

func parseNullableTime(value sql.NullString) *time.Time {
	if !value.Valid || value.String == "" {
		return nil
	}
	parsed := parseTime(value.String)
	return &parsed
}
