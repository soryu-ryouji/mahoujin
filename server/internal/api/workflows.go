package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"

	"mahoujin/server/internal/provider"
)

const maxUploadedWorkflowBytes = 4 << 20

var workflowFileNamePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,95}\.json$`)

type uploadWorkflowInput struct {
	Name      string          `json:"name"`
	Workflow  json.RawMessage `json:"workflow"`
	Overwrite bool            `json:"overwrite"`
	Discover  *bool           `json:"discover"`
}

// handleUploadNodeWorkflow writes an AI- or script-authored API workflow into
// the client's ComfyUI workflows directory through the worker, then optionally
// runs discovery so it becomes a pipeline immediately.
func (a *API) handleUploadNodeWorkflow(writer http.ResponseWriter, request *http.Request) {
	nodeID := request.PathValue("id")
	var input uploadWorkflowInput
	if err := decodeJSON(writer, request, &input); err != nil {
		a.handleError(writer, err)
		return
	}
	fileName, err := normalizeWorkflowFileName(input.Name)
	if err != nil {
		a.handleError(writer, err)
		return
	}
	if len(input.Workflow) == 0 {
		writeError(writer, http.StatusBadRequest, "validation", "workflow 必填")
		return
	}
	if len(input.Workflow) > maxUploadedWorkflowBytes {
		writeError(writer, http.StatusRequestEntityTooLarge, "too_large", "workflow 不能超过 4 MiB")
		return
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, input.Workflow); err != nil {
		writeError(writer, http.StatusBadRequest, "validation", "workflow 不是有效 JSON")
		return
	}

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
	driver, _ := a.scheduler.Providers().Get(node.Provider)
	validator, ok := driver.(provider.WorkflowWriter)
	if !ok || !a.scheduler.Providers().Capability(node).WorkflowWrite {
		writeError(writer, http.StatusBadRequest, "workflow_unsupported", "该后端不支持写入工作流")
		return
	}
	if err := validator.ValidateWorkflow(input.Workflow); err != nil {
		writeError(writer, http.StatusBadRequest, "validation", err.Error())
		return
	}
	node, err = a.scheduler.SaveWorkflow(request.Context(), nodeID, fileName, compact.Bytes(), input.Overwrite)
	if provider.IsSafe(err) {
		writeError(writer, http.StatusBadRequest, "validation", err.Error())
		return
	}
	if errors.Is(err, provider.ErrWorkflowExists) {
		writeError(writer, http.StatusConflict, "workflow_exists", "同名 workflow 已存在；更新请设置 overwrite=true")
		return
	}
	if err != nil {
		a.logger.Error("保存 workflow 失败", "node_id", nodeID, "name", fileName, "error", err)
		writeError(writer, http.StatusBadGateway, "workflow_write_failed", err.Error())
		return
	}

	discover := (input.Discover == nil || *input.Discover) && a.scheduler.Providers().Capability(node).Discovery
	response := map[string]any{
		"node": node, "workflow": map[string]any{"name": fileName, "path": "workflows/" + fileName},
	}
	if !discover {
		response["discovered"] = false
		writeJSON(writer, http.StatusOK, response)
		return
	}

	discovery, counts, warnings, err := a.discoverNode(request.Context(), node)
	if err != nil {
		a.logger.Error("workflow 已写入但发现失败", "node_id", nodeID, "name", fileName, "error", err)
		writeError(writer, http.StatusBadGateway, "discovery_failed", "workflow 已写入，但发现失败："+err.Error())
		return
	}
	refreshed, err := a.store.GetNode(request.Context(), nodeID)
	if err != nil {
		a.handleError(writer, err)
		return
	}
	workflowInfo := response["workflow"].(map[string]any)
	for _, discovered := range discovery.Workflows {
		if discovered.Path != fileName {
			continue
		}
		workflowInfo["pipeline"] = discovered.Pipeline
		workflowInfo["format"] = discovered.Format
		workflowInfo["importStatus"] = discovered.ImportStatus
		workflowInfo["message"] = discovered.Message
		break
	}
	response["node"] = refreshed
	response["discovered"] = true
	response["imported"] = counts["imported"]
	response["updated"] = counts["updated"]
	response["existing"] = counts["existing"]
	response["warnings"] = warnings
	writeJSON(writer, http.StatusOK, response)
}

func normalizeWorkflowFileName(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", invalid("workflow name 必填")
	}
	if !strings.HasSuffix(strings.ToLower(value), ".json") {
		value += ".json"
	}
	if !workflowFileNamePattern.MatchString(value) || strings.Contains(value, "..") {
		return "", invalid("workflow name 只能是 1-96 位字母、数字、点、下划线或连字符，并以 .json 结尾")
	}
	return value, nil
}
