package store

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"mahoujin/server/internal/model"
)

var ErrNodeChanged = errors.New("node configuration changed during discovery")

type PipelineSyncInput struct {
	BaseName      string
	AlternateName string
	Kind          model.PipelineKind
	InputSchema   *model.InputSchema
	Description   string
	Config        json.RawMessage
	Source        model.PipelineSource
}

type PipelineSyncResult struct {
	Pipeline string
	Status   string
	Message  string
}

func (s *Store) SyncDiscoveredPipelines(ctx context.Context, expected model.Node, inputs []PipelineSyncInput) ([]PipelineSyncResult, error) {
	results := make([]PipelineSyncResult, len(inputs))
	if len(inputs) == 0 {
		return results, nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var name, providerName, baseURL, hostID string
	err = tx.QueryRowContext(ctx, `SELECT name, provider, base_url, host_id FROM nodes WHERE id = ? AND binding=?`, expected.ID, expected.Binding).
		Scan(&name, &providerName, &baseURL, &hostID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if name != expected.Name || providerName != string(expected.Provider) || baseURL != expected.BaseURL || hostID != expected.HostID {
		return nil, ErrNodeChanged
	}

	rows, err := tx.QueryContext(ctx, `SELECT `+pipelineColumns+` FROM pipelines ORDER BY name`)
	if err != nil {
		return nil, err
	}
	byName := make(map[string]model.Pipeline)
	bySource := make(map[model.PipelineSource]string)
	for rows.Next() {
		pipeline, err := scanPipeline(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		byName[pipeline.Name] = pipeline
		if pipeline.Provider != expected.Provider {
			continue
		}
		if source, ok := pipelineSource(pipeline.Config); ok {
			if _, exists := bySource[source]; !exists {
				bySource[source] = pipeline.Name
			}
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}

	now := time.Now()
	for index, input := range inputs {
		kind := input.Kind
		if kind == "" {
			kind = model.PipelineKindImage
		}
		pipelineName, sourced := bySource[input.Source]
		existing, exists := byName[pipelineName]
		if sourced && exists {
			if input.Source.SharedDigest != "" {
				if !bytes.Equal(existing.Config, input.Config) || existing.Kind != input.Kind || encode(existing.InputSchema) != encode(input.InputSchema) {
					results[index] = PipelineSyncResult{Status: "conflict", Message: "共享管线定义不一致"}
				} else {
					results[index] = PipelineSyncResult{Pipeline: pipelineName, Status: "existing"}
				}
				continue
			}
			result := PipelineSyncResult{Pipeline: pipelineName, Status: "existing"}
			if !bytes.Equal(existing.Config, input.Config) || existing.Description != input.Description || existing.Kind != kind {
				existing.Description = input.Description
				if !bytes.Equal(existing.Config, input.Config) {
					existing.InputSchema = input.InputSchema
				}
				existing.Config = input.Config
				existing.Kind = kind
				existing.UpdatedAt = now
				if _, err := tx.ExecContext(ctx, `UPDATE pipelines SET kind = ?, description = ?, config_json = ?, input_schema = ?, updated_at = ? WHERE name = ?`,
					existing.Kind, existing.Description, string(existing.Config), encode(existing.InputSchema), formatTime(now), pipelineName); err != nil {
					return nil, err
				}
				result.Status = "updated"
			}
			results[index] = result
			continue
		}

		pipelineName = input.BaseName
		if _, conflict := byName[pipelineName]; conflict {
			pipelineName = input.AlternateName
		}
		if _, conflict := byName[pipelineName]; conflict {
			results[index] = PipelineSyncResult{Status: "conflict", Message: "同名管线已由其他来源使用，未覆盖"}
			continue
		}
		pipeline := model.Pipeline{
			Name: pipelineName, Kind: kind, Provider: expected.Provider,
			Description: input.Description, Config: input.Config, InputSchema: input.InputSchema, CreatedAt: now, UpdatedAt: now,
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO pipelines
(name, kind, provider, description, config_json, input_schema, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			pipeline.Name, pipeline.Kind, pipeline.Provider, pipeline.Description, string(pipeline.Config), encode(input.InputSchema), formatTime(now), formatTime(now)); err != nil {
			return nil, err
		}
		byName[pipelineName] = pipeline
		bySource[input.Source] = pipelineName
		results[index] = PipelineSyncResult{Pipeline: pipelineName, Status: "imported"}
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return results, nil
}

func pipelineSource(config json.RawMessage) (model.PipelineSource, bool) {
	var value struct {
		Source model.PipelineSource `json:"source"`
	}
	if err := json.Unmarshal(config, &value); err != nil || value.Source.Provider == "" || (value.Source.NodeID == "" && value.Source.SharedDigest == "") || value.Source.Path == "" {
		return model.PipelineSource{}, false
	}
	return value.Source, true
}
