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
	job, err := scanJob(s.db.QueryRowContext(ctx, `SELECT `+jobColumns+` FROM jobs WHERE id = ?`, id))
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
	return s.JobCleanups(ctx, ids)
}

func (s *Store) JobCleanups(ctx context.Context, ids []string) ([]JobCleanup, error) {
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

// ArtifactCleanup contains only information resolved from SQLite, never a
// client-supplied filename or path.
type ArtifactCleanup struct {
	ID, JobID, StoragePath string
}

func (s *Store) ArtifactCleanups(ctx context.Context, ids []string) ([]ArtifactCleanup, error) {
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	rows, err := s.db.QueryContext(ctx, `SELECT a.id, a.job_id, a.storage_path, j.status, j.slot_held
FROM artifacts a JOIN jobs j ON j.id=a.job_id WHERE a.id IN (`+placeholders(len(ids))+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]ArtifactCleanup, 0, len(ids))
	for rows.Next() {
		var item ArtifactCleanup
		var status model.JobStatus
		var held bool
		if err := rows.Scan(&item.ID, &item.JobID, &item.StoragePath, &status, &held); err != nil {
			return nil, err
		}
		if !status.Terminal() {
			return nil, ErrJobActive
		}
		if held {
			return nil, ErrJobSlotHeld
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(items) != len(ids) {
		return nil, ErrNotFound
	}
	return items, nil
}

// Recheck both ownership and eligibility at commit. Any changed or missing
// row rolls back the entire selection; job records and inputs are untouched.
func (s *Store) DeleteArtifacts(ctx context.Context, items []ArtifactCleanup) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmt, err := tx.PrepareContext(ctx, `DELETE FROM artifacts WHERE id=? AND job_id=? AND storage_path=?
AND EXISTS (SELECT 1 FROM jobs WHERE id=artifacts.job_id AND slot_held=0 AND status IN ('succeeded','failed','cancelled'))`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, item := range items {
		result, err := stmt.ExecContext(ctx, item.ID, item.JobID, item.StoragePath)
		if err != nil {
			return err
		}
		if err := requireAffected(result); err != nil {
			return err
		}
	}
	return tx.Commit()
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
