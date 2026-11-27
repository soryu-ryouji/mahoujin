package api

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"mahoujin/server/internal/model"
)

// yue2DefaultPipelineName is the single capability a YuE2 server exposes.
// Unlike ComfyUI there is no saved workflow to import, so the server creates
// this pipeline the first time an opted-in YuE2 resource comes online.
const yue2DefaultPipelineName = "yue2-song"

// ensureYuE2Pipelines registers the default YuE2 pipeline for resources that
// opted into automatic pipelines. It runs on the heartbeat path so the first
// heartbeat already returns a schedulable node; subsequent heartbeats skip the
// work because the pipeline is present in the effective set.
func (a *API) ensureYuE2Pipelines(ctx context.Context, nodes []model.Node) []model.Node {
	for index := range nodes {
		node := &nodes[index]
		if node.Provider != model.ProviderYuE2 || !node.AutoPipelines || !node.Enabled || node.Blocked {
			continue
		}
		if node.Health == model.HealthOffline || slices.Contains(node.Pipelines, yue2DefaultPipelineName) {
			continue
		}
		pipeline, created, err := a.ensureYuE2Pipeline(ctx, *node)
		if err != nil {
			a.logger.Warn("自动注册 YuE2 管线失败", "node_id", node.ID, "error", err)
			continue
		}
		node.DiscoveredPipelines = []string{pipeline.Name}
		if !slices.Contains(node.Pipelines, pipeline.Name) {
			node.Pipelines = append(node.Pipelines, pipeline.Name)
		}
		if created {
			a.logger.Info("已自动创建 YuE2 管线", "node_id", node.ID, "pipeline", pipeline.Name)
		}
	}
	return nodes
}

// ensureYuE2Pipeline creates or reuses the shared default pipeline and
// associates it with the resource. An existing pipeline with the same name but
// another provider or kind is left untouched so a typo cannot hijack it.
func (a *API) ensureYuE2Pipeline(ctx context.Context, node model.Node) (model.Pipeline, bool, error) {
	now := time.Now()
	pipeline, created, err := a.store.EnsurePipeline(ctx, model.Pipeline{
		Name:        yue2DefaultPipelineName,
		Kind:        model.PipelineKindAudio,
		Provider:    model.ProviderYuE2,
		Description: "YuE2 资源上线时自动创建；style、lyrics、duration 等由任务 input 覆盖",
		Config:      json.RawMessage(`{"output_format":"mp3"}`),
		CreatedAt:   now,
		UpdatedAt:   now,
	})
	if err != nil {
		return model.Pipeline{}, false, err
	}
	if pipeline.Provider != model.ProviderYuE2 || pipeline.Kind != model.PipelineKindAudio {
		return pipeline, created, fmt.Errorf(
			"管线 %s 已存在，但 provider=%s、kind=%s，未关联 YuE2 资源",
			pipeline.Name, pipeline.Provider, pipeline.Kind)
	}
	if err := a.store.SetNodeDiscoveredPipelines(ctx, node, []string{pipeline.Name}, now); err != nil {
		return pipeline, created, err
	}
	return pipeline, created, nil
}
