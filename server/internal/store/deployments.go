package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"mahoujin/contracts/bundle"
)

// ResetClientRoutes invalidates the previous session’s routes before the
// scheduler starts. Keep jobs, revisions, host locks, installed assignments
// and routes needed to finish or cancel running jobs intact.
func (s *Store) ResetClientRoutes(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, `UPDATE nodes SET enabled=0, pipelines_json='[]', health='offline',last_heartbeat_at=NULL;
DELETE FROM pipeline_conflicts;
DELETE FROM pipeline_routes;
DELETE FROM pipelines;`)
	if err != nil {
		return err
	}
	return tx.Commit()
}

// Regular heartbeats only need one target. Cache mirrors also need the
// pending plans of peers that permitted them as a download source.
func (s *Store) Deployment(ctx context.Context, target string) (bundle.Deployment, error) {
	var raw string
	var d bundle.Deployment
	err := s.db.QueryRowContext(ctx, "SELECT plan FROM deployments WHERE target=?", target).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return d, nil
	}
	if err != nil {
		return d, err
	}
	err = json.Unmarshal([]byte(raw), &d)
	return d, err
}

// Keep the last plan per target across Server restarts. Session grants are
// deliberately absent; both peers must check in again to resume.
func (s *Store) Deployments(ctx context.Context) (map[string]bundle.Deployment, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT plan FROM deployments`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	plans := map[string]bundle.Deployment{}
	for rows.Next() {
		var raw string
		var d bundle.Deployment
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(raw), &d); err != nil {
			return nil, err
		}
		plans[d.Target] = d
	}
	return plans, rows.Err()
}

func (s *Store) SaveDeployment(ctx context.Context, d bundle.Deployment) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO deployments(target,plan) VALUES(?,?) ON CONFLICT(target) DO UPDATE SET plan=excluded.plan`, d.Target, encode(d))
	return err
}
