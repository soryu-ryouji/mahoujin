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
	"mahoujin/server/internal/store"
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
	if node.Provider != model.ProviderComfyUI {
		writeError(writer, http.StatusBadRequest, "discovery_unsupported", "当前仅支持 ComfyUI 节点资源发现")
		return
	}
	discovery, err := a.scheduler.DiscoverNode(request.Context(), node.ID)
	if err != nil {
		a.logger.Error("ComfyUI discovery failed", "node_id", node.ID, "error", err)
		writeError(writer, http.StatusBadGateway, "discovery_failed", err.Error())
		return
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
			a.handleError(writer, err)
			return
		}
		description := fmt.Sprintf("从 ComfyUI 节点 %s 的 %s 自动导入", node.Name, source.Path)
		if len([]rune(description)) > 500 {
			description = string([]rune(description)[:500])
		}
		baseName := discoveredPipelineName(workflow.Path)
		inputs = append(inputs, store.PipelineSyncInput{
			BaseName: baseName, AlternateName: alternateDiscoveredPipelineName(baseName, node.ID, workflow.Path),
			Description: description, Config: config, Source: source,
		})
		workflowIndexes = append(workflowIndexes, index)
	}
	results, err := a.store.SyncDiscoveredPipelines(request.Context(), node, inputs)
	if errors.Is(err, store.ErrNodeChanged) {
		writeError(writer, http.StatusConflict, "node_changed", "发现期间节点配置已变化，请重试")
		return
	}
	if err != nil {
		a.handleError(writer, err)
		return
	}
	counts := map[string]int{"imported": 0, "updated": 0, "existing": 0}
	for index, result := range results {
		workflow := &discovery.Workflows[workflowIndexes[index]]
		workflow.Pipeline = result.Pipeline
		workflow.ImportStatus = result.Status
		workflow.Message = result.Message
		counts[result.Status]++
	}
	node, err = a.store.GetNode(request.Context(), node.ID)
	if err != nil {
		a.handleError(writer, err)
		return
	}
	warnings := append([]string{}, discovery.Warnings...)
	noticed := map[string]bool{}
	for _, workflow := range discovery.Workflows {
		if workflow.Pipeline == "" || noticed[workflow.Pipeline] || slices.Contains(node.Pipelines, workflow.Pipeline) {
			continue
		}
		noticed[workflow.Pipeline] = true
		warnings = append(warnings, fmt.Sprintf(
			"管线 %s 已导入，但该资源未声明它；在 client 配置的 pipelines 中加入后才能用于调度", workflow.Pipeline))
	}
	writeJSON(writer, http.StatusOK, map[string]any{
		"node": node, "system": discovery.System, "models": discovery.Models, "workflows": discovery.Workflows, "warnings": warnings,
		"monitor":  a.monitor.snapshot(node.HostID, time.Now()),
		"imported": counts["imported"], "updated": counts["updated"], "existing": counts["existing"],
	})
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
