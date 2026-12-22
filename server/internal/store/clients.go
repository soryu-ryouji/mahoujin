package store

import (
	"context"
	"errors"
)

var ErrClientBusy = errors.New("client has a running job or held slot")

func (s *Store) ClientProjectionExists(ctx context.Context, clientID string) (bool, error) {
	var exists bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(
SELECT 1 FROM nodes WHERE client_id = ?
UNION SELECT 1 FROM deployments WHERE target = ?
UNION SELECT 1 FROM pipeline_routes WHERE client_id = ?)`, clientID, clientID, clientID).Scan(&exists)
	return exists, err
}

// DeleteClient removes the persisted projection owned by an offline Client.
// Historical jobs and host safety locks are deliberately retained.
func (s *Store) DeleteClient(ctx context.Context, clientID string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var busy bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(
SELECT 1 FROM jobs JOIN nodes ON nodes.id = jobs.node_id
WHERE nodes.client_id = ? AND (jobs.status = 'running' OR jobs.slot_held = 1))`, clientID).Scan(&busy); err != nil {
		return err
	}
	if busy {
		return ErrClientBusy
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM pipeline_routes WHERE client_id = ?`, clientID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM nodes WHERE client_id = ?`, clientID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM deployments WHERE target = ?`, clientID); err != nil {
		return err
	}
	return tx.Commit()
}
