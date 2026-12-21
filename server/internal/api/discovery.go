package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	pathpkg "path"
	"slices"
	"strings"
	"time"

	"mahoujin/server/internal/model"
	"mahoujin/server/internal/provider/comfyui"
	"mahoujin/server/internal/store"
)

const (
	autoDiscoveryInterval = 5 * time.Minute
	autoDiscoveryTimeout  = 90 * time.Second
)

func (a *API) handleDiscoverNode(writer http.ResponseWriter, request *http.Request) {
	nodeID := request.PathValue("id")
	release, err := a.lockDiscovery(request.Context(), nodeID)
	if err != nil {
		a.handleError(writer, err)
		return
	}
	defer release()

	node, err := a.store.GetNode(request.Context(), nodeID)
	if err != nil {
		a.handleError(writer, err)
		return
	}
	if node.Provider == model.ProviderYuE2 {
		if !node.AutoPipelines {
			writeJSON(writer, http.StatusOK, map[string]any{
				"node": node, "pipeline": nil, "status": "manual",
				"system": nil, "models": []any{}, "workflows": []any{},
				"imported": 0, "updated": 0, "existing": 0,
				"monitor":  a.monitor.snapshot(node.ClientID, time.Now()),
				"warnings": []string{"该资源使用手动管线；设置 auto_pipelines = true 后可由 Server 自动创建 yue2-song"},
			})
			return
		}
		pipeline, created, err := a.ensureYuE2Pipeline(request.Context(), node)
		if err != nil {
			if errors.Is(err, store.ErrNodeChanged) {
				writeError(writer, http.StatusConflict, "node_changed", "注册期间节点配置已变化，请重试")
				return
			}
			writeError(writer, http.StatusConflict, "yue2_pipeline_conflict", err.Error())
			return
		}
		node, err = a.store.GetNode(request.Context(), node.ID)
		if err != nil {
			a.handleError(writer, err)
			return
		}
		status := "existing"
		if created {
			status = "imported"
		}
		writeJSON(writer, http.StatusOK, map[string]any{
			"node": node, "pipeline": pipeline, "status": status,
			"system": nil, "models": []any{}, "workflows": []any{},
			"imported": boolToInt(created), "updated": 0, "existing": boolToInt(!created),
			"monitor": a.monitor.snapshot(node.ClientID, time.Now()), "warnings": []string{},
		})
		return
	}
	if node.Provider != model.ProviderComfyUI {
		writeError(writer, http.StatusBadRequest, "discovery_unsupported", "当前仅支持 ComfyUI 和 YuE2 节点资源发现")
		return
	}
	discovery, counts, warnings, err := a.discoverNode(request.Context(), node)
	if err != nil {
		if errors.Is(err, store.ErrNodeChanged) {
			writeError(writer, http.StatusConflict, "node_changed", "发现期间节点配置已变化，请重试")
			return
		}
		a.logger.Error("ComfyUI discovery failed", "node_id", node.ID, "error", err)
		writeError(writer, http.StatusBadGateway, "discovery_failed", err.Error())
		return
	}
	node, err = a.store.GetNode(request.Context(), node.ID)
	if err != nil {
		a.handleError(writer, err)
		return
	}
	writeJSON(writer, http.StatusOK, map[string]any{
		"node": node, "system": discovery.System, "models": discovery.Models, "workflows": discovery.Workflows,
		"warnings": warnings, "monitor": a.monitor.snapshot(node.ClientID, time.Now()),
		"imported": counts["imported"], "updated": counts["updated"], "existing": counts["existing"],
	})
}

// discoverNode synchronizes the executable ComfyUI workflows of one resource.
// It is shared by the manual API and the automatic heartbeat trigger.
func (a *API) discoverNode(ctx context.Context, node model.Node) (model.NodeDiscovery, map[string]int, []string, error) {
	discovery, err := a.scheduler.DiscoverNode(ctx, node.ID)
	if err != nil {
		a.recordDiscoveryFailure(node, err)
		return discovery, nil, nil, err
	}

	inputs := []store.PipelineSyncInput{}
	workflowIndexes := []int{}
	for index := range discovery.Workflows {
		workflow := &discovery.Workflows[index]
		if !workflow.Executable {
			continue
		}
		source := model.PipelineSource{Provider: model.ProviderComfyUI, NodeID: node.ID, Path: "workflows/" + workflow.Path}
		config, err := addPipelineSource(workflow.Config, source)
		if err != nil {
			a.recordDiscoveryFailure(node, err)
			return discovery, nil, nil, err
		}
		description := fmt.Sprintf("从 ComfyUI 节点 %s 的 %s 自动导入", node.Name, source.Path)
		if len([]rune(description)) > 500 {
			description = string([]rune(description)[:500])
		}
		kind := comfyui.PipelineKind(config)
		if err := validatePipelineType(node.Provider, kind); err != nil {
			a.recordDiscoveryFailure(node, err)
			return discovery, nil, nil, err
		}
		baseName := discoveredPipelineName(workflow.Path)
		inputs = append(inputs, store.PipelineSyncInput{
			BaseName: baseName, AlternateName: alternateDiscoveredPipelineName(baseName, node.ID, workflow.Path),
			Kind: kind, Description: description, Config: config, Source: source,
		})
		workflowIndexes = append(workflowIndexes, index)
	}
	results, err := a.store.SyncDiscoveredPipelines(ctx, node, inputs)
	if err != nil {
		if !errors.Is(err, store.ErrNodeChanged) {
			a.recordDiscoveryFailure(node, err)
		}
		return discovery, nil, nil, err
	}
	counts := map[string]int{"imported": 0, "updated": 0, "existing": 0}
	discovered := make([]string, 0, len(results))
	for index, result := range results {
		workflow := &discovery.Workflows[workflowIndexes[index]]
		workflow.Pipeline = result.Pipeline
		workflow.ImportStatus = result.Status
		workflow.Message = result.Message
		counts[result.Status]++
		if result.Pipeline != "" {
			discovered = append(discovered, result.Pipeline)
		}
	}
	slices.Sort(discovered)
	discovered = slices.Compact(discovered)
	if err := a.store.SetNodeDiscoveredPipelines(ctx, node, discovered, time.Now()); err != nil {
		if !errors.Is(err, store.ErrNodeChanged) {
			a.recordDiscoveryFailure(node, err)
		}
		return discovery, counts, nil, err
	}

	warnings := append([]string{}, discovery.Warnings...)
	updated, err := a.store.GetNode(ctx, node.ID)
	if err != nil {
		return discovery, counts, warnings, err
	}
	for _, workflow := range discovery.Workflows {
		if workflow.Pipeline == "" || slices.Contains(updated.Pipelines, workflow.Pipeline) {
			continue
		}
		warnings = append(warnings, fmt.Sprintf(
			"管线 %s 已导入，但该资源未启用 autoPipelines；设置 autoPipelines 或把管线加入 pipelines 后才能用于调度", workflow.Pipeline))
	}
	return discovery, counts, warnings, nil
}

// maybeAutoDiscover starts discovery for resources that opted in and whose
// last attempt is older than the interval. The per-node lock and the global
// semaphore keep heartbeat traffic from piling up discovery work.
func (a *API) maybeAutoDiscover(nodes []model.Node) {
	now := time.Now()
	for _, node := range nodes {
		if !node.AutoPipelines || node.Provider != model.ProviderComfyUI || !node.Enabled || node.Blocked ||
			node.Health == model.HealthOffline {
			continue
		}
		if node.LastDiscoveryAttemptAt != nil && now.Sub(*node.LastDiscoveryAttemptAt) < autoDiscoveryInterval {
			continue
		}
		go a.autoDiscoverNode(node)
	}
}

func (a *API) autoDiscoverNode(node model.Node) {
	release, ok := a.tryLockDiscovery(node.ID)
	if !ok {
		return
	}
	defer release()
	select {
	case a.discoverySem <- struct{}{}:
	default:
		return
	}
	defer func() { <-a.discoverySem }()

	ctx, cancel := context.WithTimeout(context.Background(), autoDiscoveryTimeout)
	defer cancel()
	discovery, counts, warnings, err := a.discoverNode(ctx, node)
	if err != nil {
		a.logger.Warn("自动发现资源失败", "node_id", node.ID, "error", err)
		return
	}
	a.logger.Info("自动发现资源完成", "node_id", node.ID, "workflows", len(discovery.Workflows),
		"imported", counts["imported"], "updated", counts["updated"], "existing", counts["existing"])
	for _, warning := range warnings {
		a.logger.Warn("自动发现提示", "node_id", node.ID, "warning", warning)
	}
}

func (a *API) recordDiscoveryFailure(node model.Node, cause error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := a.store.SetNodeDiscoveryFailure(ctx, node, cause.Error(), time.Now()); err != nil &&
		!errors.Is(err, store.ErrNodeChanged) {
		a.logger.Warn("记录资源发现失败状态失败", "node_id", node.ID, "error", err)
	}
}

func (a *API) lockDiscovery(ctx context.Context, nodeID string) (func(), error) {
	a.discoveryMu.Lock()
	if a.discoveryLocks == nil {
		a.discoveryLocks = make(map[string]chan struct{})
	}
	lock := a.discoveryLocks[nodeID]
	if lock == nil {
		lock = make(chan struct{}, 1)
		a.discoveryLocks[nodeID] = lock
	}
	a.discoveryMu.Unlock()
	select {
	case lock <- struct{}{}:
		return func() { <-lock }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (a *API) tryLockDiscovery(nodeID string) (func(), bool) {
	a.discoveryMu.Lock()
	if a.discoveryLocks == nil {
		a.discoveryLocks = make(map[string]chan struct{})
	}
	lock := a.discoveryLocks[nodeID]
	if lock == nil {
		lock = make(chan struct{}, 1)
		a.discoveryLocks[nodeID] = lock
	}
	a.discoveryMu.Unlock()
	select {
	case lock <- struct{}{}:
		return func() { <-lock }, true
	default:
		return nil, false
	}
}

func addPipelineSource(config json.RawMessage, source model.PipelineSource) (json.RawMessage, error) {
	var object map[string]json.RawMessage
	if err := json.Unmarshal(config, &object); err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(source)
	if err != nil {
		return nil, err
	}
	object["source"] = encoded
	return json.Marshal(object)
}

func pipelineHasSource(config json.RawMessage, expected model.PipelineSource) bool {
	var value struct {
		Source model.PipelineSource `json:"source"`
	}
	if err := json.Unmarshal(config, &value); err != nil {
		return false
	}
	return value.Source == expected
}

func discoveredPipelineName(workflowPath string) string {
	base := strings.TrimSuffix(pathpkg.Base(workflowPath), pathpkg.Ext(workflowPath))
	slug := pipelineSlug(base)
	if slug == "" {
		slug = "workflow"
	}
	return truncatePipelineName("comfyui-"+slug, "")
}

func alternateDiscoveredPipelineName(base, nodeID, workflowPath string) string {
	digest := sha256.Sum256([]byte(nodeID + "\x00" + workflowPath))
	suffix := "-" + hex.EncodeToString(digest[:4])
	return truncatePipelineName(base, suffix)
}

func truncatePipelineName(base, suffix string) string {
	base = strings.Trim(base, "-.")
	maxBase := 64 - len(suffix)
	if len(base) > maxBase {
		base = strings.Trim(base[:maxBase], "-.")
	}
	if base == "" {
		base = "comfyui-workflow"
		if len(base) > maxBase {
			base = base[:maxBase]
		}
	}
	return base + suffix
}

func boolToInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

func pipelineSlug(value string) string {
	value = strings.ToLower(value)
	var result strings.Builder
	separator := false
	for _, character := range value {
		if (character >= 'a' && character <= 'z') || (character >= '0' && character <= '9') {
			if separator && result.Len() > 0 {
				result.WriteByte('-')
			}
			separator = false
			result.WriteRune(character)
		} else {
			separator = true
		}
	}
	return strings.Trim(result.String(), "-")
}
