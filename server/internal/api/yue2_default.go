package api

import (
	"context"
	"slices"
	"time"

	"mahoujin/server/internal/model"
)

// Only reconnect an existing pipeline so previously accepted work can drain.
// Neither a heartbeat nor discovery may recreate the retired pipeline.
func (a *API) ensureYuE2Pipelines(ctx context.Context, nodes []model.Node) []model.Node {
	const name = "yue2-song"
	for i := range nodes {
		node := &nodes[i]
		if node.Provider != model.ProviderYuE2 || !node.AutoPipelines || slices.Contains(node.Pipelines, name) {
			continue
		}
		pipeline, err := a.store.GetPipeline(ctx, name)
		if err != nil || pipeline.Provider != model.ProviderYuE2 || pipeline.Kind != model.PipelineKindAudio {
			continue
		}
		if err := a.store.SetNodeDiscoveredPipelines(ctx, *node, []string{name}, time.Now()); err != nil {
			a.logger.Warn("恢复旧管线关联失败", "node_id", node.ID, "error", err)
			continue
		}
		node.DiscoveredPipelines = []string{name}
		node.Pipelines = append(node.Pipelines, name)
	}
	return nodes
}
