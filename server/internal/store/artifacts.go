package store

import (
	"context"
	"database/sql"
	"errors"

	"mahoujin/server/internal/model"
)

type StoredArtifact struct {
	Artifact    model.Artifact
	StoragePath string
}

func scanArtifact(scanner interface{ Scan(...any) error }) (StoredArtifact, error) {
	var stored StoredArtifact
	var createdAt string
	err := scanner.Scan(&stored.Artifact.ID, &stored.Artifact.JobID, &stored.Artifact.Name,
		&stored.Artifact.MediaType, &stored.Artifact.Size, &stored.StoragePath, &createdAt)
	if errors.Is(err, sql.ErrNoRows) {
		return stored, ErrNotFound
	}
	if err != nil {
		return stored, err
	}
	stored.Artifact.CreatedAt = parseTime(createdAt)
	stored.Artifact.URL = "/api/v1/artifacts/" + stored.Artifact.ID + "/content"
	return stored, nil
}

const artifactColumns = `id, job_id, name, media_type, size, storage_path, created_at`

func (s *Store) CreateArtifact(ctx context.Context, artifact model.Artifact, storagePath string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO artifacts
(id, job_id, name, media_type, size, storage_path, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		artifact.ID, artifact.JobID, artifact.Name, artifact.MediaType, artifact.Size, storagePath, formatTime(artifact.CreatedAt))
	return err
}

func (s *Store) ListArtifacts(ctx context.Context, jobID string) ([]model.Artifact, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+artifactColumns+` FROM artifacts WHERE job_id = ? ORDER BY created_at, id`, jobID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	artifacts := []model.Artifact{}
	for rows.Next() {
		stored, err := scanArtifact(rows)
		if err != nil {
			return nil, err
		}
		artifacts = append(artifacts, stored.Artifact)
	}
	return artifacts, rows.Err()
}

func (s *Store) ListStoredArtifacts(ctx context.Context, jobID string) ([]StoredArtifact, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+artifactColumns+` FROM artifacts WHERE job_id = ? ORDER BY created_at, id`, jobID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	artifacts := []StoredArtifact{}
	for rows.Next() {
		stored, err := scanArtifact(rows)
		if err != nil {
			return nil, err
		}
		artifacts = append(artifacts, stored)
	}
	return artifacts, rows.Err()
}

func (s *Store) GetArtifact(ctx context.Context, id string) (StoredArtifact, error) {
	return scanArtifact(s.db.QueryRowContext(ctx, `SELECT `+artifactColumns+` FROM artifacts WHERE id = ?`, id))
}

func (s *Store) DeleteArtifact(ctx context.Context, id string) error {
	result, err := s.db.ExecContext(ctx, `DELETE FROM artifacts WHERE id = ?`, id)
	if err != nil {
		return err
	}
	return requireAffected(result)
}
