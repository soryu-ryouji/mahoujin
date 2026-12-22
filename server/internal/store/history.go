package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"mahoujin/server/internal/model"
)

var ErrJobActive = errors.New("job is not terminal")
var ErrJobSlotHeld = errors.New("job still holds a recovery slot")

type JobCleanup struct {
	Job       model.Job
	Artifacts []StoredArtifact
}

func (s *Store) JobCleanup(ctx context.Context, id string) (JobCleanup, error) {
	job, err := s.GetJob(ctx, id)
	if err != nil {
		return JobCleanup{}, err
	}
	artifacts, err := s.ListStoredArtifacts(ctx, id)
	if err != nil {
		return JobCleanup{}, err
	}
	return JobCleanup{Job: job, Artifacts: artifacts}, nil
}

// JobCleanupCandidates returns terminal jobs whose completion is older than
// cutoff. Held recovery slots never become cleanup candidates.
func (s *Store) JobCleanupCandidates(ctx context.Context, cutoff time.Time, limit int) ([]JobCleanup, error) {
	query := `SELECT id FROM jobs
WHERE status IN ('succeeded', 'failed', 'cancelled') AND slot_held = 0
AND finished_at IS NOT NULL AND julianday(finished_at) < julianday(?)
ORDER BY finished_at, id`
	args := []any{formatTime(cutoff)}
	if limit > 0 {
		query += ` LIMIT ?`
		args = append(args, limit)
	}
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	candidates := make([]JobCleanup, 0, len(ids))
	for _, id := range ids {
		candidate, err := s.JobCleanup(ctx, id)
		if err != nil {
			return nil, err
		}
		candidates = append(candidates, candidate)
	}
	return candidates, nil
}

// DeleteJobs deletes a validated batch and cascades artifact rows. The caller
// stages files first and restores them if this transaction fails.
func (s *Store) DeleteJobs(ctx context.Context, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	arguments := make([]any, 0, len(ids))
	arguments = append(arguments, ids[0])
	for _, id := range ids[1:] {
		arguments = append(arguments, id)
	}
	rows, err := tx.QueryContext(ctx, `SELECT id, status, slot_held FROM jobs WHERE id IN (`+placeholders(len(ids))+`)`, arguments...)
	if err != nil {
		return err
	}
	found := make(map[string]bool, len(ids))
	for rows.Next() {
		var id string
		var status model.JobStatus
		var slotHeld bool
		if err := rows.Scan(&id, &status, &slotHeld); err != nil {
			rows.Close()
			return err
		}
		if !status.Terminal() {
			rows.Close()
			return fmt.Errorf("%w: %s", ErrJobActive, id)
		}
		if slotHeld {
			rows.Close()
			return fmt.Errorf("%w: %s", ErrJobSlotHeld, id)
		}
		found[id] = true
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, id := range ids {
		if !found[id] {
			return fmt.Errorf("%w: %s", ErrNotFound, id)
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM jobs WHERE id IN (`+placeholders(len(ids))+`)`, arguments...); err != nil {
		return err
	}
	// Revisions are immutable job snapshots. Drop only snapshots orphaned by
	// this deletion; future submissions can recreate a current pipeline digest.
	if _, err := tx.ExecContext(ctx, `DELETE FROM pipeline_revisions
WHERE NOT EXISTS (SELECT 1 FROM jobs WHERE jobs.pipeline_revision = pipeline_revisions.revision)`); err != nil {
		return err
	}
	return tx.Commit()
}

// RemainingJobFiles returns exact file:<id> references outside the deletion
// batch. JSON tree traversal avoids substring matches in prompts or titles.
func (s *Store) RemainingJobFiles(ctx context.Context, excludedIDs []string) (map[string]struct{}, error) {
	query := `SELECT DISTINCT tree.value FROM jobs, json_tree(jobs.input_json) AS tree
WHERE tree.type = 'text' AND tree.value LIKE 'file:%'`
	arguments := []any{}
	if len(excludedIDs) > 0 {
		query += ` AND jobs.id NOT IN (` + placeholders(len(excludedIDs)) + `)`
		for _, id := range excludedIDs {
			arguments = append(arguments, id)
		}
	}
	rows, err := s.db.QueryContext(ctx, query, arguments...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	references := map[string]struct{}{}
	for rows.Next() {
		var reference string
		if err := rows.Scan(&reference); err != nil {
			return nil, err
		}
		references[reference] = struct{}{}
	}
	return references, rows.Err()
}
