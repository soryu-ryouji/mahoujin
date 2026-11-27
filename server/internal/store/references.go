package store

import (
	"context"

	"mahoujin/server/internal/model"
)

func (s *Store) NodeHasRunningJob(ctx context.Context, nodeID string) (bool, error) {
	return s.jobReferenceExists(ctx, `SELECT EXISTS(SELECT 1 FROM jobs WHERE node_id = ? AND status = ?)`, nodeID, model.JobRunning)
}

func (s *Store) HostHasRunningJob(ctx context.Context, hostID string) (bool, error) {
	return s.jobReferenceExists(ctx, `SELECT EXISTS(SELECT 1 FROM jobs WHERE host_id = ? AND status = ?)`, hostID, model.JobRunning)
}

func (s *Store) PipelineHasJobs(ctx context.Context, name string) (bool, error) {
	return s.jobReferenceExists(ctx, `SELECT EXISTS(SELECT 1 FROM jobs WHERE pipeline_name = ?)`, name)
}

func (s *Store) jobReferenceExists(ctx context.Context, query string, args ...any) (bool, error) {
	var exists bool
	err := s.db.QueryRowContext(ctx, query, args...).Scan(&exists)
	return exists, err
}
