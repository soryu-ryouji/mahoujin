package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"

	"mahoujin/server/internal/model"
)

const jobFields = `pipeline_revision, request_hash,slot_held,id, idempotency_key, pipeline_name, kind, provider, input_json, status,
attempt, max_attempts, node_id, host_id, remote_job_id, error, created_at, updated_at, started_at, finished_at`
const jobColumns = jobFields + `, owner_id, COALESCE((SELECT username FROM users WHERE users.id=jobs.owner_id),'')`
const activeUser = `enabled=1 AND deleted_at IS NULL AND (expires_at IS NULL OR julianday(expires_at)>julianday('now'))`
const activeJobOwner = `(owner_id='' OR EXISTS(SELECT 1 FROM users WHERE users.id=jobs.owner_id AND ` + activeUser + `))`

func scanJob(scanner interface{ Scan(...any) error }) (model.Job, error) {
	var job model.Job
	var input, createdAt, updatedAt string
	var startedAt, finishedAt sql.NullString
	err := scanner.Scan(&job.PipelineRevision, &job.RequestHash, &job.SlotHeld, &job.ID, &job.IdempotencyKey, &job.Pipeline, &job.Kind, &job.Provider, &input,
		&job.Status, &job.Attempt, &job.MaxAttempts, &job.NodeID, &job.HostID, &job.RemoteJobID,
		&job.Error, &createdAt, &updatedAt, &startedAt, &finishedAt, &job.OwnerID, &job.OwnerUsername)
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
	p, err := s.GetPipeline(ctx, job.Pipeline)
	if err != nil {
		return model.Job{}, false, err
	}
	return s.Enqueue(ctx, job, p)
}

// Enqueue persists exactly the validated definition, even if the catalog updates
// the pipeline concurrently. Queue scans never materialize workflow blobs.
func (s *Store) Enqueue(ctx context.Context, job model.Job, p model.Pipeline) (model.Job, bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return model.Job{}, false, err
	}
	defer tx.Rollback()
	if p.Name == "" {
		return model.Job{}, false, errors.New("缺少管线快照")
	}
	if p.Name != job.Pipeline || p.Kind != job.Kind || p.Provider != job.Provider {
		return model.Job{}, false, errors.New("任务与管线定义不一致")
	}
	// A submit may still be processing a large body when an admin disables
	// its account. Check in the same transaction as the queue insertion.
	if job.OwnerID != "" {
		var active bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM users WHERE id=? AND "+activeUser+")", job.OwnerID).Scan(&active); err != nil {
			return model.Job{}, false, err
		}
		if !active {
			return model.Job{}, false, ErrNotFound
		}
	}
	p.Revision = p.Digest()

	job.PipelineRevision = p.Revision
	if _, err = tx.ExecContext(ctx, "INSERT INTO pipeline_revisions(revision,snapshot) VALUES (?,?) ON CONFLICT DO NOTHING", p.Revision, encode(p)); err != nil {
		return model.Job{}, false, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO jobs
(owner_id,needs_upload,pipeline_revision,request_hash,id, idempotency_key, pipeline_name, kind, provider, input_json, status, attempt, max_attempts,
node_id, host_id, remote_job_id, error, created_at, updated_at, started_at, finished_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, '', '', '', '', ?, ?, NULL, NULL)`,
		job.OwnerID, job.NeedsUpload, p.Revision, job.RequestHash, job.ID, job.IdempotencyKey, job.Pipeline, job.Kind, job.Provider, string(job.Input), job.Status,
		job.Attempt, job.MaxAttempts, formatTime(job.CreatedAt), formatTime(job.UpdatedAt))
	if err == nil {
		if err := tx.Commit(); err != nil {
			return model.Job{}, false, err
		}
		job.Artifacts = []model.Artifact{}
		return job, true, nil
	}
	tx.Rollback()
	existing, getErr := s.GetJobByIdempotencyKey(ctx, job.OwnerID, job.IdempotencyKey)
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

func (s *Store) GetJobByIdempotencyKey(ctx context.Context, owner, key string) (model.Job, error) {
	job, err := scanJob(s.db.QueryRowContext(ctx, `SELECT `+jobColumns+` FROM jobs WHERE owner_id = ? AND idempotency_key = ?`, owner, key))
	if err != nil {
		return job, err
	}
	job.Artifacts, err = s.ListArtifacts(ctx, job.ID)
	return job, err
}

func (s *Store) ListJobs(ctx context.Context, status model.JobStatus, limit int) ([]model.Job, error) {
	return s.listJobs(ctx, status, limit, nil, false)
}

// ListUserJobs filters before LIMIT. Only the scheduler uses ListJobs without
// a viewer. Administrators receive complete records for every account.
func (s *Store) ListUserJobs(ctx context.Context, status model.JobStatus, limit int, viewer User, mine bool) ([]model.Job, error) {
	if viewer.ID == "" {
		return nil, ErrNotFound
	}
	return s.listJobs(ctx, status, limit, &viewer, mine)
}

func (s *Store) listJobs(ctx context.Context, status model.JobStatus, limit int, viewer *User, mine bool) ([]model.Job, error) {
	query := `SELECT ` + jobColumns + ` FROM jobs WHERE 1=1`
	args := []any{}
	if viewer != nil && (viewer.Role != "admin" || mine) {
		query += " AND owner_id = ?"
		args = append(args, viewer.ID)
	}
	if status != "" {
		query += ` AND status = ?`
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
	visible := make([]*model.Job, 0, len(jobs))
	for index := range jobs {
		j := &jobs[index]
		if viewer != nil && viewer.Role != "admin" && j.OwnerID != "" && j.OwnerID != viewer.ID {
			*j = model.Job{
				ID: j.ID, OwnerID: j.OwnerID, OwnerUsername: j.OwnerUsername,
				Pipeline: j.Pipeline, Kind: j.Kind, Provider: j.Provider, Status: j.Status,
				Attempt: j.Attempt, MaxAttempts: j.MaxAttempts, NodeID: j.NodeID, HostID: j.HostID, SlotHeld: j.SlotHeld,
				CreatedAt: j.CreatedAt, UpdatedAt: j.UpdatedAt, StartedAt: j.StartedAt, FinishedAt: j.FinishedAt,
				Input: []byte("{}"), Artifacts: []model.Artifact{},
			}
			continue
		}
		visible = append(visible, j)
	}
	// One query covers a full API page. Bound the parameter count for larger
	// scheduler scans, and never include IDs from redacted rows.
	for batch := range slices.Chunk(visible, 500) {
		if err := s.attachJobArtifacts(ctx, batch); err != nil {
			return nil, err
		}
	}
	return jobs, nil
}

func (s *Store) attachJobArtifacts(ctx context.Context, jobs []*model.Job) error {
	ids := make([]any, len(jobs))
	byID := make(map[string]*model.Job, len(jobs))
	for i, job := range jobs {
		ids[i] = job.ID
		byID[job.ID] = job
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+artifactColumns+` FROM artifacts
WHERE job_id IN (`+placeholders(len(ids))+`) ORDER BY job_id, created_at, id`, ids...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		stored, err := scanArtifact(rows)
		if err != nil {
			return err
		}
		job := byID[stored.Artifact.JobID]
		job.Artifacts = append(job.Artifacts, stored.Artifact)
	}
	return rows.Err()
}

// RequireOwnership checks the whole selection before any scheduler or file
// operation. Job and artifact IDs never change owners. Administrators can
// operate on every record, including pre-account records with an empty owner.
func (s *Store) RequireOwnership(ctx context.Context, user User, ids []string, artifacts bool) error {
	if user.ID == "" || len(ids) == 0 {
		return ErrNotFound
	}
	query := "SELECT count(*) FROM jobs j WHERE j.id IN ("
	if artifacts {
		query = "SELECT count(*) FROM artifacts a JOIN jobs j ON a.job_id=j.id WHERE a.id IN ("
	}
	query += placeholders(len(ids)) + ") AND (j.owner_id=? OR ?)"
	args := make([]any, 0, len(ids)+2)
	for _, id := range ids {
		args = append(args, id)
	}
	var count int
	if err := s.db.QueryRowContext(ctx, query, append(args, user.ID, user.Role == "admin")...).Scan(&count); err != nil {
		return err
	}
	if count != len(ids) {
		return ErrNotFound
	}
	return nil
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
WHERE id = ? AND status = 'queued' AND pipeline_name = ?
AND `+activeJobOwner+`
AND EXISTS (
    SELECT 1 FROM nodes WHERE nodes.id = ? AND nodes.host_id = ? AND nodes.provider = jobs.provider
    AND (nodes.binding='' OR EXISTS (SELECT 1 FROM json_each(nodes.capability_json,'$.kinds') AS k WHERE k.value=jobs.kind))
    AND (
       (nodes.host_id<>'' AND NOT EXISTS
         (SELECT 1 FROM jobs AS active WHERE active.host_id=nodes.host_id AND active.status='running'))
       OR (nodes.host_id='' AND (SELECT COUNT(*) FROM jobs AS active WHERE active.node_id=nodes.id
          AND (active.status='running' OR active.slot_held=1)) < nodes.capacity)
    )
    AND (nodes.binding='' OR jobs.needs_upload=0 OR json_extract(nodes.capability_json,'$.fileUpload')=1)
    AND nodes.base_url = ? AND nodes.binding = ? AND nodes.enabled = 1 AND nodes.blocked = 0 AND nodes.health = 'online'
    AND (nodes.binding='' OR julianday(nodes.last_heartbeat_at)>=julianday(?) AND
         EXISTS (SELECT 1 FROM pipeline_routes pp WHERE pp.name=jobs.pipeline_name
                    AND pp.client_id=nodes.client_id AND pp.resource_id=nodes.resource_id AND pp.revision=jobs.pipeline_revision))
    AND EXISTS (SELECT 1 FROM json_each(nodes.pipelines_json) WHERE json_each.value = ?)
)
AND NOT EXISTS (SELECT 1 FROM host_blocks WHERE host_blocks.host_id = ?)`,
		node.ID, node.HostID, formatTime(assignedAt), formatTime(assignedAt), id, pipeline,
		node.ID, node.HostID, node.BaseURL, node.Binding, formatTime(assignedAt.Add(-model.HeartbeatTimeout)), pipeline, node.HostID)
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
WHERE host_id<>'' AND host_id IN (SELECT host_id FROM jobs WHERE status = 'running' AND remote_job_id = '')`, reason, now); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE jobs SET status = 'failed',
slot_held=(host_id=''),
error = CASE WHEN host_id='' THEN '控制器重启，远端提交状态未知，已保留并发名额' ELSE '控制器在确认远端任务编号前重启；主机已锁定，确认 GPU 空闲后可解锁' END, updated_at = ?, finished_at = ?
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
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(DISTINCT host_id) FROM nodes WHERE host_id<>''`).Scan(&summary.Hosts.Total); err != nil {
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

// Queued returns only routing metadata, in enqueue order. Input and snapshot
// are read once, after the database has granted capacity.
func (s *Store) Queued(ctx context.Context) ([]model.Job, error) {
	// Expirations and retries of jobs that were running at disable time
	// must not leave unclaimable work in the shared queue.
	now := formatTime(time.Now())
	if _, err := s.db.ExecContext(ctx, `UPDATE jobs SET status='cancelled', updated_at=?, finished_at=?
WHERE status='queued' AND NOT `+activeJobOwner, now, now); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id,pipeline_name,provider,kind,needs_upload FROM jobs WHERE status='queued' ORDER BY rowid`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var jobs []model.Job
	for rows.Next() {
		var j model.Job
		if err := rows.Scan(&j.ID, &j.Pipeline, &j.Provider, &j.Kind, &j.NeedsUpload); err != nil {
			return nil, err
		}
		jobs = append(jobs, j)
	}
	return jobs, rows.Err()
}
