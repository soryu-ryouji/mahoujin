package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"mahoujin/server/internal/model"
)

const pipelineColumns = `name, alias, kind, provider, description, config_json, input_schema, outputs_json, created_at, updated_at`

func scanPipeline(scanner interface{ Scan(...any) error }) (model.Pipeline, error) {
	var pipeline model.Pipeline
	var config, schema, outputs, createdAt, updatedAt string
	err := scanner.Scan(&pipeline.Name, &pipeline.Alias, &pipeline.Kind, &pipeline.Provider, &pipeline.Description,
		&config, &schema, &outputs, &createdAt, &updatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return pipeline, ErrNotFound
	}
	if err != nil {
		return pipeline, err
	}
	pipeline.Config = []byte(config)
	if err := json.Unmarshal([]byte(schema), &pipeline.InputSchema); err != nil {
		return pipeline, err
	}
	if err := json.Unmarshal([]byte(outputs), &pipeline.Outputs); err != nil {
		return pipeline, err
	}
	pipeline.Revision = pipeline.Digest()
	pipeline.CreatedAt = parseTime(createdAt)
	pipeline.UpdatedAt = parseTime(updatedAt)
	return pipeline, nil
}

func (s *Store) GetPipeline(ctx context.Context, name string) (model.Pipeline, error) {
	return scanPipeline(s.db.QueryRowContext(ctx, `SELECT `+pipelineColumns+` FROM pipelines WHERE name = ?`, name))
}

func (s *Store) CreatePipeline(ctx context.Context, pipeline model.Pipeline) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO pipelines
(name, alias, kind, provider, description, config_json, input_schema, outputs_json, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		pipeline.Name, pipeline.Alias, pipeline.Kind, pipeline.Provider, pipeline.Description, string(pipeline.Config), encode(pipeline.InputSchema), encode(pipeline.Outputs),
		formatTime(pipeline.CreatedAt), formatTime(pipeline.UpdatedAt))
	return err
}

// Only validated, JSON-serializable contract values reach persistence.
func encode(value any) string {
	b, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	return string(b)
}
func (s *Store) GetRevision(ctx context.Context, revision string) (model.Pipeline, error) {
	var snapshot string
	var p model.Pipeline
	err := s.db.QueryRowContext(ctx, "SELECT snapshot FROM pipeline_revisions WHERE revision=?", revision).Scan(&snapshot)
	if err != nil {
		return p, err
	}
	if err = json.Unmarshal([]byte(snapshot), &p); err != nil {
		return p, err
	}
	if p.Digest() != revision {
		return p, errors.New("管线版本校验失败")
	}
	return p, nil
}
