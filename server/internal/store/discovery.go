package store

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sort"
	"time"

	"mahoujin/server/internal/model"
)

var ErrNodeChanged = errors.New("node configuration changed during discovery")

type PipelineSyncInput struct {
	BaseName      string
	AlternateName string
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

	var name, providerName, baseURL, hostID, rawPipelines string
	err = tx.QueryRowContext(ctx, `SELECT name, provider, base_url, host_id, pipelines_json FROM nodes WHERE id = ?`, expected.ID).
		Scan(&name, &providerName, &baseURL, &hostID, &rawPipelines)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if name != expected.Name || providerName != string(expected.Provider) || baseURL != expected.BaseURL || hostID != expected.HostID || expected.Provider != model.ProviderComfyUI {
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
	attached := []string{}
	for index, input := range inputs {
		pipelineName, sourced := bySource[input.Source]
		existing, exists := byName[pipelineName]
		if sourced && exists {
			result := PipelineSyncResult{Pipeline: pipelineName, Status: "existing"}
			if !bytes.Equal(existing.Config, input.Config) || existing.Description != input.Description {
				existing.Description = input.Description
				existing.Config = input.Config
				existing.UpdatedAt = now
				if _, err := tx.ExecContext(ctx, `UPDATE pipelines SET description = ?, config_json = ?, updated_at = ? WHERE name = ?`,
					existing.Description, string(existing.Config), formatTime(now), pipelineName); err != nil {
					return nil, err
				}
				result.Status = "updated"
			}
			results[index] = result
			attached = append(attached, pipelineName)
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
			Name: pipelineName, Kind: model.PipelineKindImage, Provider: model.ProviderComfyUI,
			Description: input.Description, Config: input.Config, CreatedAt: now, UpdatedAt: now,
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO pipelines
(name, kind, provider, description, config_json, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			pipeline.Name, pipeline.Kind, pipeline.Provider, pipeline.Description, string(pipeline.Config), formatTime(now), formatTime(now)); err != nil {
			return nil, err
		}
		byName[pipelineName] = pipeline
		bySource[input.Source] = pipelineName
		results[index] = PipelineSyncResult{Pipeline: pipelineName, Status: "imported"}
		attached = append(attached, pipelineName)
	}

	if len(attached) > 0 {
		var pipelines []string
		if err := json.Unmarshal([]byte(rawPipelines), &pipelines); err != nil {
			return nil, err
		}
		seen := make(map[string]struct{}, len(pipelines)+len(attached))
		for _, pipeline := range pipelines {
			seen[pipeline] = struct{}{}
		}
		for _, pipeline := range attached {
			seen[pipeline] = struct{}{}
		}
		pipelines = pipelines[:0]
		for pipeline := range seen {
			pipelines = append(pipelines, pipeline)
		}
		sort.Strings(pipelines)
		encoded, err := json.Marshal(pipelines)
		if err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE nodes SET pipelines_json = ?, updated_at = ? WHERE id = ?`, string(encoded), formatTime(now), expected.ID); err != nil {
			return nil, err
		}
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
	if err := json.Unmarshal(config, &value); err != nil || value.Source.Provider == "" || value.Source.NodeID == "" || value.Source.Path == "" {
		return model.PipelineSource{}, false
	}
	return value.Source, true
}
