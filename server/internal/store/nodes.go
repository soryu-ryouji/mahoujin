package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"mahoujin/server/internal/model"
)

var ErrNotFound = errors.New("not found")
var ErrNodeBusy = errors.New("node has a running job")
var ErrHostBlocked = errors.New("host is blocked")

const nodeColumns = `id, name, provider, base_url, host_id, pipelines_json, enabled,
EXISTS(SELECT 1 FROM host_blocks WHERE host_blocks.host_id = nodes.host_id), health,
status_message, last_checked_at, last_assigned_at, created_at, updated_at`

func scanNode(scanner interface{ Scan(...any) error }) (model.Node, error) {
	var node model.Node
	var pipelines string
	var enabled, blocked int
	var lastChecked, lastAssigned sql.NullString
	var createdAt, updatedAt string
	err := scanner.Scan(&node.ID, &node.Name, &node.Provider, &node.BaseURL, &node.HostID,
		&pipelines, &enabled, &blocked, &node.Health, &node.StatusMessage, &lastChecked, &lastAssigned,
		&createdAt, &updatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return node, ErrNotFound
	}
	if err != nil {
		return node, err
	}
	if err := json.Unmarshal([]byte(pipelines), &node.Pipelines); err != nil {
		return node, fmt.Errorf("decode node pipelines: %w", err)
	}
	if node.Pipelines == nil {
		node.Pipelines = []string{}
	}
	node.Enabled = enabled != 0
	node.Blocked = blocked != 0
	node.LastCheckedAt = parseNullableTime(lastChecked)
	node.LastAssignedAt = parseNullableTime(lastAssigned)
	node.CreatedAt = parseTime(createdAt)
	node.UpdatedAt = parseTime(updatedAt)
	return node, nil
}

func (s *Store) ListNodes(ctx context.Context) ([]model.Node, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+nodeColumns+` FROM nodes ORDER BY host_id, name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	nodes := []model.Node{}
	for rows.Next() {
		node, err := scanNode(rows)
		if err != nil {
			return nil, err
		}
		nodes = append(nodes, node)
	}
	return nodes, rows.Err()
}

func (s *Store) GetNode(ctx context.Context, id string) (model.Node, error) {
	return scanNode(s.db.QueryRowContext(ctx, `SELECT `+nodeColumns+` FROM nodes WHERE id = ?`, id))
}

func (s *Store) CreateNode(ctx context.Context, node model.Node) error {
	pipelines, err := json.Marshal(node.Pipelines)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO nodes
(id, name, provider, base_url, host_id, pipelines_json, enabled, blocked, health, status_message,
last_checked_at, last_assigned_at, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		node.ID, node.Name, node.Provider, node.BaseURL, node.HostID, string(pipelines), node.Enabled, node.Blocked,
		node.Health, node.StatusMessage, nullableTime(node.LastCheckedAt), nullableTime(node.LastAssignedAt),
		formatTime(node.CreatedAt), formatTime(node.UpdatedAt))
	return err
}

func (s *Store) UpdateNode(ctx context.Context, node model.Node) error {
	pipelines, err := json.Marshal(node.Pipelines)
	if err != nil {
		return err
	}
	result, err := s.db.ExecContext(ctx, `UPDATE nodes SET name = ?, provider = ?, base_url = ?, host_id = ?,
pipelines_json = ?, enabled = ?, health = ?, status_message = ?, last_checked_at = ?, updated_at = ?
WHERE id = ? AND NOT EXISTS (SELECT 1 FROM host_blocks WHERE host_blocks.host_id = nodes.host_id) AND NOT EXISTS
(SELECT 1 FROM jobs WHERE jobs.node_id = nodes.id AND jobs.status = 'running')`, node.Name, node.Provider, node.BaseURL,
		node.HostID, string(pipelines), node.Enabled, node.Health, node.StatusMessage, nullableTime(node.LastCheckedAt),
		formatTime(node.UpdatedAt), node.ID)
	if err != nil {
		return err
	}
	if count, countErr := result.RowsAffected(); countErr != nil {
		return countErr
	} else if count > 0 {
		return nil
	}
	return s.nodeMutationError(ctx, node.ID)
}

func (s *Store) DeleteNode(ctx context.Context, id string) error {
	result, err := s.db.ExecContext(ctx, `DELETE FROM nodes WHERE id = ? AND NOT EXISTS (SELECT 1 FROM host_blocks WHERE host_blocks.host_id = nodes.host_id) AND NOT EXISTS
(SELECT 1 FROM jobs WHERE jobs.node_id = nodes.id AND jobs.status = 'running')`, id)
	if err != nil {
		return err
	}
	if count, countErr := result.RowsAffected(); countErr != nil {
		return countErr
	} else if count > 0 {
		return nil
	}
	return s.nodeMutationError(ctx, id)
}

func (s *Store) nodeMutationError(ctx context.Context, id string) error {
	var blocked bool
	var running bool
	var exists bool
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM host_blocks WHERE host_id = (SELECT host_id FROM nodes WHERE id = ?)),
EXISTS(SELECT 1 FROM jobs WHERE node_id = ? AND status = 'running'),
EXISTS(SELECT 1 FROM nodes WHERE id = ?)`, id, id, id).Scan(&blocked, &running, &exists); err != nil {
		return err
	}
	if !exists {
		return ErrNotFound
	}
	if blocked {
		return ErrHostBlocked
	}
	if running {
		return ErrNodeBusy
	}
	return ErrNotFound
}

func (s *Store) UpdateNodeHealth(ctx context.Context, id string, expectedProvider model.Provider, expectedBaseURL string,
	health model.Health, message string, checkedAt time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE nodes SET health = ?,
status_message = CASE WHEN blocked = 1 THEN status_message ELSE ? END,
last_checked_at = ?, updated_at = ? WHERE id = ? AND provider = ? AND base_url = ?`,
		health, message, formatTime(checkedAt), formatTime(checkedAt), id, expectedProvider, expectedBaseURL)
	// A configuration edit invalidates an in-flight probe; a zero-row update is
	// intentionally ignored because the probe belongs to the old endpoint.
	return err
}

func (s *Store) HostBlocked(ctx context.Context, hostID string) (bool, error) {
	var blocked bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM host_blocks WHERE host_id = ?)`, hostID).Scan(&blocked)
	return blocked, err
}

func (s *Store) BlockHost(ctx context.Context, hostID, jobID, reason string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := formatTime(time.Now())
	if _, err := tx.ExecContext(ctx, `INSERT INTO host_blocks(host_id, job_id, reason, created_at) VALUES (?, ?, ?, ?)
ON CONFLICT(host_id) DO UPDATE SET job_id = excluded.job_id, reason = excluded.reason`, hostID, jobID, reason, now); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE nodes SET blocked = 1, status_message = ?, updated_at = ? WHERE host_id = ?`,
		reason, now, hostID); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) UnblockHost(ctx context.Context, hostID string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM host_blocks WHERE host_id = ?`, hostID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE nodes SET blocked = 0, health = 'unknown', status_message = '',
last_checked_at = NULL, updated_at = ? WHERE host_id = ?`, formatTime(time.Now()), hostID); err != nil {
		return err
	}
	return tx.Commit()
}

func requireAffected(result sql.Result) error {
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		return ErrNotFound
	}
	return nil
}
