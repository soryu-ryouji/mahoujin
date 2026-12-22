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
	s := &Store{db: db}
	if err := s.createTables(); err != nil {
		db.Close()
		return nil, err
	}
	if _, err := db.Exec(`PRAGMA journal_mode = WAL; PRAGMA foreign_keys = ON; PRAGMA busy_timeout = 5000;`); err != nil {
		db.Close()
		return nil, fmt.Errorf("configure database: %w", err)
	}
	return s, nil
}

func (s *Store) Close() error {
	return s.db.Close()
}

func (s *Store) createTables() error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.Exec(`
CREATE TABLE IF NOT EXISTS deployments (
    target TEXT PRIMARY KEY,
    plan TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS nodes (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    provider TEXT NOT NULL,
    base_url TEXT NOT NULL,
    host_id TEXT NOT NULL,
    capacity INTEGER NOT NULL DEFAULT 1 CHECK(capacity BETWEEN 1 AND 128),
    client_id TEXT NOT NULL DEFAULT '',
    resource_id TEXT NOT NULL DEFAULT '',
    worker_url TEXT NOT NULL DEFAULT '',
    capability_json TEXT NOT NULL DEFAULT '{}',
    binding TEXT NOT NULL DEFAULT '',
    last_heartbeat_at TEXT,
    pipelines_json TEXT NOT NULL,
    enabled INTEGER NOT NULL,
    blocked INTEGER NOT NULL DEFAULT 0,
    health TEXT NOT NULL,
    status_message TEXT NOT NULL DEFAULT '',
    last_checked_at TEXT,
    last_assigned_at TEXT,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    CHECK ((host_id <> '' AND capacity = 1 AND COALESCE(json_extract(capability_json,'$.target'),'host')='host') OR
           (host_id = '' AND client_id <> '' AND COALESCE(json_extract(capability_json,'$.target'),'')='slots'))
);
CREATE TABLE IF NOT EXISTS host_blocks (
    host_id TEXT PRIMARY KEY,
    job_id TEXT NOT NULL,
    reason TEXT NOT NULL,
    created_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS pipelines (
    name TEXT PRIMARY KEY,
    alias TEXT NOT NULL DEFAULT '',
    kind TEXT NOT NULL,
    provider TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    config_json TEXT NOT NULL,
    input_schema TEXT NOT NULL DEFAULT 'null',
    outputs_json TEXT NOT NULL DEFAULT 'null',
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS pipeline_revisions (
    revision TEXT PRIMARY KEY,
    snapshot TEXT NOT NULL
);
-- Keep confirmed routes visible during transient disconnections.
CREATE TABLE IF NOT EXISTS pipeline_routes (
    client_id TEXT NOT NULL,
    resource_id TEXT NOT NULL,
    name TEXT NOT NULL REFERENCES pipelines(name) ON DELETE CASCADE,
    digest TEXT NOT NULL,
    revision TEXT NOT NULL,
    PRIMARY KEY(client_id, resource_id, name)
);
CREATE INDEX IF NOT EXISTS pipeline_routes_name ON pipeline_routes(name);
CREATE TABLE IF NOT EXISTS pipeline_conflicts (
    node_id TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    name TEXT NOT NULL REFERENCES pipelines(name) ON DELETE CASCADE,
    PRIMARY KEY(node_id, name)
);
CREATE TABLE IF NOT EXISTS jobs (
    pipeline_revision TEXT NOT NULL REFERENCES pipeline_revisions(revision),
    request_hash TEXT NOT NULL DEFAULT '',
    slot_held INTEGER NOT NULL DEFAULT 0,
    id TEXT PRIMARY KEY,
    idempotency_key TEXT NOT NULL UNIQUE,
    pipeline_name TEXT NOT NULL,
    kind TEXT NOT NULL,
    provider TEXT NOT NULL,
    input_json TEXT NOT NULL,
    needs_upload INTEGER NOT NULL DEFAULT 0,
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
CREATE INDEX IF NOT EXISTS jobs_slots ON jobs(node_id,status,slot_held);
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
		return fmt.Errorf("create database: %w", err)
	}
	if err := ensurePipelineAlias(tx); err != nil {
		return fmt.Errorf("migrate database: %w", err)
	}
	return tx.Commit()
}

// ensurePipelineAlias upgrades databases created before pipelines carried a
// display alias. New databases already have the column.
func ensurePipelineAlias(tx *sql.Tx) error {
	rows, err := tx.Query(`PRAGMA table_info(pipelines)`)
	if err != nil {
		return err
	}
	found := false
	for rows.Next() {
		var cid, notNull, pk int
		var name, columnType string
		var defaultValue sql.NullString
		if err := rows.Scan(&cid, &name, &columnType, &notNull, &defaultValue, &pk); err != nil {
			rows.Close()
			return err
		}
		if name == "alias" {
			found = true
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if found {
		return nil
	}
	_, err = tx.Exec(`ALTER TABLE pipelines ADD COLUMN alias TEXT NOT NULL DEFAULT ''`)
	return err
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
