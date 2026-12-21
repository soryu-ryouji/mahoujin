package store

import (
	"context"
	"encoding/json"

	"mahoujin/contracts/bundle"
)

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
