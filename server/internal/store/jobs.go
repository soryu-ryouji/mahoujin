package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"mahoujin/server/internal/model"
)

const jobColumns = `id, idempotency_key, pipeline_name, kind, provider, input_json, status,
attempt, max_attempts, node_id, host_id, remote_job_id, error, created_at, updated_at, started_at, finished_at`

func scanJob(scanner interface{ Scan(...any) error }) (model.Job, error) {
	var job model.Job
	var input, createdAt, updatedAt string
	var startedAt, finishedAt sql.NullString
	err := scanner.Scan(&job.ID, &job.IdempotencyKey, &job.Pipeline, &job.Kind, &job.Provider, &input,
		&job.Status, &job.Attempt, &job.MaxAttempts, &job.NodeID, &job.HostID, &job.RemoteJobID,
		&job.Error, &createdAt, &updatedAt, &startedAt, &finishedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return job, ErrNotFound
	}
	if err != nil {
		return job, err
	}
	job.Input = []byte(input)
	job.CreatedAt = parseTime(createdAt)
	job.UpdatedAt = parseTime(updatedAt)
	job.StartedAt = parseNullableTime(startedAt)
	job.FinishedAt = parseNullableTime(finishedAt)
	job.Artifacts = []model.Artifact{}
	return job, nil
}

func (s *Store) CreateJob(ctx context.Context, job model.Job) (model.Job, bool, error) {
	_, err := s.db.ExecContext(ctx, `INSERT INTO jobs
(id, idempotency_key, pipeline_name, kind, provider, input_json, status, attempt, max_attempts,
node_id, host_id, remote_job_id, error, created_at, updated_at, started_at, finished_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, '', '', '', '', ?, ?, NULL, NULL)`,
		job.ID, job.IdempotencyKey, job.Pipeline, job.Kind, job.Provider, string(job.Input), job.Status,
		job.Attempt, job.MaxAttempts, formatTime(job.CreatedAt), formatTime(job.UpdatedAt))
	if err == nil {
		job.Artifacts = []model.Artifact{}
		return job, true, nil
	}
	existing, getErr := s.GetJobByIdempotencyKey(ctx, job.IdempotencyKey)
	if getErr == nil {
		return existing, false, nil
	}
	return model.Job{}, false, fmt.Errorf("create job: %w", err)
}

func (s *Store) GetJob(ctx context.Context, id string) (model.Job, error) {
	job, err := scanJob(s.db.QueryRowContext(ctx, `SELECT `+jobColumns+` FROM jobs WHERE id = ?`, id))
	if err != nil {
		return job, err
	}
	job.Artifacts, err = s.ListArtifacts(ctx, id)
	return job, err
}

func (s *Store) GetJobByIdempotencyKey(ctx context.Context, key string) (model.Job, error) {
	job, err := scanJob(s.db.QueryRowContext(ctx, `SELECT `+jobColumns+` FROM jobs WHERE idempotency_key = ?`, key))
	if err != nil {
		return job, err
	}
	job.Artifacts, err = s.ListArtifacts(ctx, job.ID)
	return job, err
}

func (s *Store) ListJobs(ctx context.Context, status model.JobStatus, limit int) ([]model.Job, error) {
	query := `SELECT ` + jobColumns + ` FROM jobs`
	args := []any{}
	if status != "" {
		query += ` WHERE status = ?`
		args = append(args, status)
	}
	query += ` ORDER BY created_at DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	jobs := []model.Job{}
	for rows.Next() {
		job, scanErr := scanJob(rows)
		if scanErr != nil {
			rows.Close()
			return nil, scanErr
		}
		jobs = append(jobs, job)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	for index := range jobs {
		jobs[index].Artifacts, err = s.ListArtifacts(ctx, jobs[index].ID)
		if err != nil {
			return nil, err
		}
	}
	return jobs, nil
}

func (s *Store) ListRunningJobs(ctx context.Context) ([]model.Job, error) {
	return s.ListJobs(ctx, model.JobRunning, 10000)
}

func (s *Store) ClaimJob(ctx context.Context, id string, node model.Node, pipeline string, assignedAt time.Time) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `UPDATE jobs SET status = 'running', attempt = attempt + 1,
node_id = ?, host_id = ?, error = '', updated_at = ?, started_at = COALESCE(started_at, ?), finished_at = NULL
WHERE id = ? AND status = 'queued' AND NOT EXISTS
    (SELECT 1 FROM jobs AS active WHERE active.host_id = ? AND active.status = 'running')
AND EXISTS (
    SELECT 1 FROM nodes WHERE nodes.id = ? AND nodes.host_id = ? AND nodes.provider = jobs.provider
    AND nodes.base_url = ? AND nodes.enabled = 1 AND nodes.blocked = 0 AND nodes.health = 'online'
    AND (
        EXISTS (SELECT 1 FROM json_each(nodes.pipelines_json) WHERE json_each.value = ?)
        OR (nodes.auto_pipelines = 1 AND EXISTS
            (SELECT 1 FROM json_each(nodes.discovered_pipelines_json) WHERE json_each.value = ?))
    )
)
AND NOT EXISTS (SELECT 1 FROM host_blocks WHERE host_blocks.host_id = ?)`,
		node.ID, node.HostID, formatTime(assignedAt), formatTime(assignedAt), id, node.HostID,
		node.ID, node.HostID, node.BaseURL, pipeline, pipeline, node.HostID)
	if err != nil {
		return false, err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return false, err
	}
	if count == 0 {
		return false, nil
	}
	if _, err := tx.ExecContext(ctx, `UPDATE nodes SET last_assigned_at = ?, updated_at = ? WHERE id = ?`,
		formatTime(assignedAt), formatTime(assignedAt), node.ID); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

// RecordSubmission saves the ID and failure together. ClaimJob clears error;
// a running job with an ID and an error must resume cleanup, not fetch results.
func (s *Store) RecordSubmission(ctx context.Context, id, remoteJobID, submissionError string) error {
	result, err := s.db.ExecContext(ctx, `UPDATE jobs SET remote_job_id = ?, error = ?, updated_at = ? WHERE id = ? AND status = 'running'`,
		remoteJobID, submissionError, formatTime(time.Now()), id)
	if err != nil {
		return err
	}
	return requireAffected(result)
}

func (s *Store) FinishJob(ctx context.Context, id string, status model.JobStatus, message string) error {
	now := formatTime(time.Now())
	result, err := s.db.ExecContext(ctx, `UPDATE jobs SET status = ?, error = ?, updated_at = ?, finished_at = ?
WHERE id = ? AND status IN ('queued', 'running')`, status, message, now, now, id)
	if err != nil {
		return err
	}
	return requireAffected(result)
}

func (s *Store) CancelQueued(ctx context.Context, id string) error {
	now := formatTime(time.Now())
	result, err := s.db.ExecContext(ctx, `UPDATE jobs SET status = 'cancelled', error = '', updated_at = ?, finished_at = ?
WHERE id = ? AND status = 'queued'`, now, now, id)
	if err != nil {
		return err
	}
	return requireAffected(result)
}

func (s *Store) RequeueJob(ctx context.Context, id, message string) error {
	result, err := s.db.ExecContext(ctx, `UPDATE jobs SET status = 'queued', node_id = '', host_id = '',
remote_job_id = '', error = ?, updated_at = ?, started_at = NULL WHERE id = ? AND status = 'running'`,
		message, formatTime(time.Now()), id)
	if err != nil {
		return err
	}
	return requireAffected(result)
}

func (s *Store) FailOrphanedSubmissions(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := formatTime(time.Now())
	reason := "控制器重启后无法确认提交结果；请检查该主机所有生成服务，确认空闲后解锁"
	if _, err := tx.ExecContext(ctx, `INSERT INTO host_blocks(host_id, job_id, reason, created_at)
SELECT host_id, id, ?, ? FROM jobs WHERE status = 'running' AND remote_job_id = '' AND host_id <> ''
ON CONFLICT(host_id) DO UPDATE SET job_id = excluded.job_id, reason = excluded.reason`, reason, now); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE nodes SET blocked = 1, status_message = ?, updated_at = ?
WHERE host_id IN (SELECT host_id FROM jobs WHERE status = 'running' AND remote_job_id = '')`, reason, now); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE jobs SET status = 'failed',
error = '控制器在确认远端任务编号前重启；主机已锁定，确认 GPU 空闲后可解锁', updated_at = ?, finished_at = ?
WHERE status = 'running' AND remote_job_id = ''`, now, now); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) Summary(ctx context.Context) (model.Summary, error) {
	var summary model.Summary
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*),
COALESCE(SUM(CASE WHEN health = 'online' AND enabled = 1 THEN 1 ELSE 0 END), 0),
COALESCE(SUM(CASE WHEN health = 'offline' AND enabled = 1 THEN 1 ELSE 0 END), 0) FROM nodes`).Scan(
		&summary.Nodes.Total, &summary.Nodes.Online, &summary.Nodes.Offline)
	if err != nil {
		return summary, err
	}
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(DISTINCT host_id) FROM nodes`).Scan(&summary.Hosts.Total); err != nil {
		return summary, err
	}
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(DISTINCT CASE WHEN status = 'running' THEN node_id END),
COALESCE(SUM(CASE WHEN status = 'queued' THEN 1 ELSE 0 END), 0),
COALESCE(SUM(CASE WHEN status = 'running' THEN 1 ELSE 0 END), 0),
COALESCE(SUM(CASE WHEN status = 'succeeded' THEN 1 ELSE 0 END), 0),
COALESCE(SUM(CASE WHEN status = 'failed' THEN 1 ELSE 0 END), 0),
COALESCE(SUM(CASE WHEN status = 'cancelled' THEN 1 ELSE 0 END), 0)
FROM jobs`).Scan(&summary.Nodes.Busy, &summary.Jobs.Queued, &summary.Jobs.Running,
		&summary.Jobs.Succeeded, &summary.Jobs.Failed, &summary.Jobs.Cancelled); err != nil {
		return summary, err
	}
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM (
SELECT host_id FROM host_blocks
UNION SELECT host_id FROM jobs WHERE status = 'running' AND host_id <> ''
)`).Scan(&summary.Hosts.Busy); err != nil {
		return summary, err
	}
	return summary, nil
}
