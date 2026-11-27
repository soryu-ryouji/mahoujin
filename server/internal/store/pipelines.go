package store

import (
	"context"
	"database/sql"
	"errors"

	"mahoujin/server/internal/model"
)

const pipelineColumns = `name, kind, provider, description, config_json, created_at, updated_at`

func scanPipeline(scanner interface{ Scan(...any) error }) (model.Pipeline, error) {
	var pipeline model.Pipeline
	var config, createdAt, updatedAt string
	err := scanner.Scan(&pipeline.Name, &pipeline.Kind, &pipeline.Provider, &pipeline.Description,
		&config, &createdAt, &updatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return pipeline, ErrNotFound
	}
	if err != nil {
		return pipeline, err
	}
	pipeline.Config = []byte(config)
	pipeline.CreatedAt = parseTime(createdAt)
	pipeline.UpdatedAt = parseTime(updatedAt)
	return pipeline, nil
}

func (s *Store) ListPipelines(ctx context.Context) ([]model.Pipeline, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+pipelineColumns+` FROM pipelines ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	pipelines := []model.Pipeline{}
	for rows.Next() {
		pipeline, err := scanPipeline(rows)
		if err != nil {
			return nil, err
		}
		pipelines = append(pipelines, pipeline)
	}
	return pipelines, rows.Err()
}

func (s *Store) GetPipeline(ctx context.Context, name string) (model.Pipeline, error) {
	return scanPipeline(s.db.QueryRowContext(ctx, `SELECT `+pipelineColumns+` FROM pipelines WHERE name = ?`, name))
}

func (s *Store) CreatePipeline(ctx context.Context, pipeline model.Pipeline) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO pipelines
(name, kind, provider, description, config_json, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		pipeline.Name, pipeline.Kind, pipeline.Provider, pipeline.Description, string(pipeline.Config),
		formatTime(pipeline.CreatedAt), formatTime(pipeline.UpdatedAt))
	return err
}

// EnsurePipeline inserts the pipeline only when its name is unused, then
// returns the stored row. It never overwrites an existing pipeline: callers
// must check provider and kind before associating it with a resource.
func (s *Store) EnsurePipeline(ctx context.Context, pipeline model.Pipeline) (model.Pipeline, bool, error) {
	result, err := s.db.ExecContext(ctx, `INSERT INTO pipelines
(name, kind, provider, description, config_json, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(name) DO NOTHING`,
		pipeline.Name, pipeline.Kind, pipeline.Provider, pipeline.Description, string(pipeline.Config),
		formatTime(pipeline.CreatedAt), formatTime(pipeline.UpdatedAt))
	if err != nil {
		return model.Pipeline{}, false, err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return model.Pipeline{}, false, err
	}
	stored, err := s.GetPipeline(ctx, pipeline.Name)
	if err != nil {
		return model.Pipeline{}, false, err
	}
	return stored, affected > 0, nil
}

func (s *Store) UpdatePipeline(ctx context.Context, originalName string, pipeline model.Pipeline) error {
	result, err := s.db.ExecContext(ctx, `UPDATE pipelines SET name = ?, kind = ?, provider = ?, description = ?,
config_json = ?, updated_at = ? WHERE name = ?`, pipeline.Name, pipeline.Kind, pipeline.Provider,
		pipeline.Description, string(pipeline.Config), formatTime(pipeline.UpdatedAt), originalName)
	if err != nil {
		return err
	}
	return requireAffected(result)
}

func (s *Store) DeletePipeline(ctx context.Context, name string) error {
	result, err := s.db.ExecContext(ctx, `DELETE FROM pipelines WHERE name = ?`, name)
	if err != nil {
		return err
	}
	return requireAffected(result)
}
