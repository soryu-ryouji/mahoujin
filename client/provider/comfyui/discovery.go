package comfyui

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	pathpkg "path"
	"sort"
	"strings"
	"time"

	"mahoujin/contracts/model"
)

const (
	maxObjectInfoBytes    = 64 << 20
	maxWorkflowListBytes  = 16 << 20
	maxWorkflowBytes      = 8 << 20
	maxTotalWorkflowBytes = 64 << 20
	maxRemoteWorkflows    = 100
)

type objectInfoInput struct {
	Required map[string]json.RawMessage `json:"required"`
	Optional map[string]json.RawMessage `json:"optional"`
}

type objectInfoNode struct {
	Input objectInfoInput `json:"input"`
}

type systemStatsResponse struct {
	System struct {
		OS             string `json:"os"`
		RAMTotal       int64  `json:"ram_total"`
		RAMFree        int64  `json:"ram_free"`
		ComfyUIVersion string `json:"comfyui_version"`
		PythonVersion  string `json:"python_version"`
		PyTorchVersion string `json:"pytorch_version"`
		EmbeddedPython bool   `json:"embedded_python"`
	} `json:"system"`
	Devices []struct {
		Name           string   `json:"name"`
		Type           string   `json:"type"`
		Index          int      `json:"index"`
		VRAMTotal      int64    `json:"vram_total"`
		VRAMFree       int64    `json:"vram_free"`
		TorchVRAMTotal int64    `json:"torch_vram_total"`
		TorchVRAMFree  int64    `json:"torch_vram_free"`
		GPUUtilization *float64 `json:"gpu_utilization"`
		GPUUtil        *float64 `json:"gpu_util"`
		Utilization    *float64 `json:"utilization"`
	} `json:"devices"`
}

type modelSet struct {
	names      map[string]struct{}
	nodeTypes  map[string]struct{}
	inputNames map[string]struct{}
}

func (c *Client) Discover(ctx context.Context, node model.Node) (model.NodeDiscovery, error) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	result := model.NodeDiscovery{
		Models: []model.DiscoveredModel{}, Workflows: []model.DiscoveredWorkflow{}, Warnings: []string{},
	}
	body, err := c.readRemote(ctx, node, "/object_info", maxObjectInfoBytes)
	if err != nil {
		return result, fmt.Errorf("读取 ComfyUI object_info: %w", err)
	}
	var info map[string]objectInfoNode
	if err := json.Unmarshal(body, &info); err != nil {
		return result, fmt.Errorf("解析 ComfyUI object_info: %w", err)
	}
	result.Models = discoverModels(info)
	stats, err := c.readSystemStats(ctx, node)
	if err != nil {
		result.Warnings = append(result.Warnings, "无法读取 ComfyUI 硬件统计："+err.Error())
	} else {
		result.System = stats
	}

	paths, err := c.listWorkflowPaths(ctx, node)
	if err != nil {
		result.Warnings = append(result.Warnings, "无法读取 ComfyUI 已保存 workflow："+err.Error())
		return result, nil
	}
	result.WorkflowsComplete = len(paths) <= maxRemoteWorkflows
	if len(paths) > maxRemoteWorkflows {
		result.Warnings = append(result.Warnings, fmt.Sprintf("ComfyUI workflow 超过 %d 个，仅处理排序后的前 %d 个", maxRemoteWorkflows, maxRemoteWorkflows))
		paths = paths[:maxRemoteWorkflows]
	}
	var totalWorkflowBytes int64
	for _, workflowPath := range paths {
		remaining := maxTotalWorkflowBytes - totalWorkflowBytes
		if remaining <= 0 {
			result.WorkflowsComplete = false
			result.Warnings = append(result.Warnings, "workflow 总大小达到 64 MiB 上限，剩余文件未处理")
			break
		}
		limit := min(int64(maxWorkflowBytes), remaining)
		body, err := c.readRemote(ctx, node, "/api/userdata/"+escapeWorkflowPath(workflowPath), limit)
		if err != nil {
			result.WorkflowsComplete = false
			result.Warnings = append(result.Warnings, fmt.Sprintf("读取 workflow %s 失败：%v", workflowPath, err))
			if limit < maxWorkflowBytes {
				break
			}
			continue
		}
		totalWorkflowBytes += int64(len(body))
		w := parseDiscoveredWorkflow(workflowPath, body)
		if w.Format == "unknown" {
			result.WorkflowsComplete = false
		}
		result.Workflows = append(result.Workflows, w)
	}
	return result, nil
}

func (c *Client) readSystemStats(ctx context.Context, node model.Node) (*model.NodeSystemStats, error) {
	body, err := c.readRemote(ctx, node, "/system_stats", 4<<20)
	if err != nil {
		return nil, err
	}
	var response systemStatsResponse
	if err := json.Unmarshal(body, &response); err != nil {
		return nil, err
	}
	stats := &model.NodeSystemStats{
		System: model.NodeSystemInfo{
			OS: response.System.OS, RAMTotal: response.System.RAMTotal, RAMFree: response.System.RAMFree,
			ComfyUIVersion: response.System.ComfyUIVersion, PythonVersion: response.System.PythonVersion,
			PyTorchVersion: response.System.PyTorchVersion, EmbeddedPython: response.System.EmbeddedPython,
		},
		Devices: []model.NodeDeviceInfo{}, CollectedAt: time.Now().UTC(),
	}
	for _, device := range response.Devices {
		utilization := device.GPUUtilization
		if utilization == nil {
			utilization = device.GPUUtil
		}
		if utilization == nil {
			utilization = device.Utilization
		}
		stats.Devices = append(stats.Devices, model.NodeDeviceInfo{
			Name: device.Name, Type: device.Type, Index: device.Index,
			VRAMTotal: device.VRAMTotal, VRAMFree: device.VRAMFree,
			TorchVRAMTotal: device.TorchVRAMTotal, TorchVRAMFree: device.TorchVRAMFree, GPUUtilization: utilization,
		})
	}
	return stats, nil
}

func (c *Client) readRemote(ctx context.Context, node model.Node, route string, limit int64) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint(node, route), nil)
	if err != nil {
		return nil, err
	}
	response, err := c.httpClient().Do(request)
	if err != nil {
		return nil, err
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, responseError(response)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > limit {
		return nil, fmt.Errorf("响应超过 %d 字节", limit)
	}
	return body, nil
}

func discoverModels(info map[string]objectInfoNode) []model.DiscoveredModel {
	sets := make(map[string]*modelSet)
	for nodeType, node := range info {
		for _, section := range []map[string]json.RawMessage{node.Input.Required, node.Input.Optional} {
			for inputName, raw := range section {
				options := stringOptions(raw)
				kind := modelKind(nodeType, inputName, options)
				if kind == "" {
					continue
				}
				set := sets[kind]
				if set == nil {
					set = &modelSet{names: map[string]struct{}{}, nodeTypes: map[string]struct{}{}, inputNames: map[string]struct{}{}}
					sets[kind] = set
				}
				set.nodeTypes[nodeType] = struct{}{}
				set.inputNames[inputName] = struct{}{}
				for _, option := range options {
					set.names[option] = struct{}{}
				}
			}
		}
	}
	kinds := make([]string, 0, len(sets))
	for kind := range sets {
		kinds = append(kinds, kind)
	}
	sort.Strings(kinds)
	models := make([]model.DiscoveredModel, 0, len(kinds))
	for _, kind := range kinds {
		set := sets[kind]
		models = append(models, model.DiscoveredModel{
			Kind: kind, Names: sortedSet(set.names), NodeTypes: sortedSet(set.nodeTypes), InputNames: sortedSet(set.inputNames),
		})
	}
	return models
}

func stringOptions(raw json.RawMessage) []string {
	var tuple []json.RawMessage
	if err := json.Unmarshal(raw, &tuple); err != nil || len(tuple) == 0 {
		return nil
	}
	var values []any
	if err := json.Unmarshal(tuple[0], &values); err != nil {
		return nil
	}
	options := make([]string, 0, len(values))
	for _, value := range values {
		if text, ok := value.(string); ok && strings.TrimSpace(text) != "" {
			options = append(options, text)
		}
	}
	return options
}

func modelKind(nodeType, inputName string, options []string) string {
	if len(options) == 0 {
		return ""
	}
	normalized := strings.ToLower(inputName)
	switch normalized {
	case "ckpt_name", "checkpoint_name":
		return "checkpoints"
	case "lora_name":
		return "loras"
	case "vae_name":
		return "vae"
	case "clip_name":
		return "clip"
	case "clip_vision_name":
		return "clip_vision"
	case "unet_name", "diffusion_model_name":
		return "diffusion_models"
	case "control_net_name", "controlnet_name":
		return "controlnet"
	case "style_model_name":
		return "style_models"
	case "upscale_model_name":
		return "upscale_models"
	case "ipadapter_name":
		return "ipadapter"
	case "hypernetwork_name":
		return "hypernetworks"
	case "embedding_name":
		return "embeddings"
	case "audio_model_name":
		return "audio_models"
	case "tts_model_name":
		return "tts_models"
	case "vocoder_name":
		return "vocoders"
	case "model_name":
		if strings.Contains(strings.ToLower(nodeType), "upscale") {
			return "upscale_models"
		}
		return "models"
	}
	if !strings.HasSuffix(normalized, "_name") {
		return ""
	}
	for _, option := range options {
		if hasModelExtension(option) {
			return strings.TrimSuffix(normalized, "_name")
		}
	}
	return ""
}

func hasModelExtension(name string) bool {
	switch strings.ToLower(pathpkg.Ext(name)) {
	case ".safetensors", ".ckpt", ".pt", ".pth", ".gguf", ".bin", ".onnx", ".sft", ".pkl":
		return true
	}
	return false
}

func sortedSet(set map[string]struct{}) []string {
	values := make([]string, 0, len(set))
	for value := range set {
		values = append(values, value)
	}
	sort.Strings(values)
	return values
}

func (c *Client) listWorkflowPaths(ctx context.Context, node model.Node) ([]string, error) {
	body, err := c.readRemote(ctx, node, "/api/userdata?dir=workflows&recurse=true&split=true&full_info=false", maxWorkflowListBytes)
	if err != nil {
		return nil, err
	}
	value, err := decodeJSON(body)
	if err != nil {
		return nil, fmt.Errorf("解析 workflow 列表: %w", err)
	}
	set := make(map[string]struct{})
	collectWorkflowPaths(value, set)
	if list, ok := value.([]any); len(set) == 0 && (!ok || len(list) > 0) {
		return nil, fmt.Errorf("无法确认 workflow 列表是否为空")
	}
	paths := make([]string, 0, len(set))
	for workflowPath := range set {
		paths = append(paths, workflowPath)
	}
	sort.Strings(paths)
	return paths, nil
}

func collectWorkflowPaths(value any, destination map[string]struct{}) {
	switch typed := value.(type) {
	case []any:
		for _, child := range typed {
			if components, ok := child.([]any); ok {
				if len(components) > 0 {
					collectWorkflowPaths(components[0], destination)
				}
				continue
			}
			collectWorkflowPaths(child, destination)
		}
	case string:
		if workflowPath, ok := normalizeWorkflowPath(typed); ok {
			destination[workflowPath] = struct{}{}
		}
	case map[string]any:
		for _, key := range []string{"path", "file", "filename"} {
			if text, ok := typed[key].(string); ok {
				collectWorkflowPaths(text, destination)
				return
			}
		}
		for _, key := range []string{"workflows", "files", "items", "paths"} {
			if child, ok := typed[key]; ok {
				collectWorkflowPaths(child, destination)
				return
			}
		}
		if name, ok := typed["name"].(string); ok {
			collectWorkflowPaths(name, destination)
			return
		}
		for key, child := range typed {
			if _, ok := normalizeWorkflowPath(key); ok {
				collectWorkflowPaths(key, destination)
			} else {
				collectWorkflowPaths(child, destination)
			}
		}
	}
}

func normalizeWorkflowPath(value string) (string, bool) {
	value = strings.ReplaceAll(strings.TrimSpace(value), "\\", "/")
	value = strings.TrimPrefix(value, "./")
	value = strings.TrimPrefix(value, "workflows/")
	cleaned := pathpkg.Clean(value)
	if cleaned == "." || strings.HasPrefix(cleaned, "/") || cleaned == ".." || strings.HasPrefix(cleaned, "../") || !strings.HasSuffix(strings.ToLower(cleaned), ".json") {
		return "", false
	}
	return cleaned, true
}

func escapeWorkflowPath(workflowPath string) string {
	return url.PathEscape("workflows/" + workflowPath)
}

func parseDiscoveredWorkflow(workflowPath string, body []byte) model.DiscoveredWorkflow {
	workflow := model.DiscoveredWorkflow{
		Name: strings.TrimSuffix(pathpkg.Base(workflowPath), pathpkg.Ext(workflowPath)), Path: workflowPath,
		Format: "unknown", ImportStatus: "unsupported", Message: "不是可识别的 ComfyUI workflow",
	}
	value, err := decodeJSON(body)
	if err != nil {
		workflow.Message = "workflow JSON 无效：" + err.Error()
		return workflow
	}
	if object, ok := value.(map[string]any); ok {
		if _, hasNodes := object["nodes"]; hasNodes {
			workflow.Format = "ui"
			workflow.Message = "ComfyUI 页面格式不能直接提交，请从页面导出 API Format"
			return workflow
		}
		for _, key := range []string{"prompt", "workflow"} {
			if wrapped, ok := object[key].(map[string]any); ok && validAPIWorkflow(wrapped) {
				value = wrapped
				break
			}
		}
	}
	object, ok := value.(map[string]any)
	if !ok || !validAPIWorkflow(object) {
		return workflow
	}
	config, err := json.Marshal(map[string]any{"workflow": object})
	if err != nil {
		workflow.Message = "编码 workflow 失败：" + err.Error()
		return workflow
	}
	workflow.Format = "api"
	workflow.Executable = true
	workflow.ImportStatus = "pending"
	workflow.Message = ""
	workflow.Config = config
	workflow.Kind = PipelineKind(config)
	workflow.Pipeline = workflowName(workflowPath)
	workflow.InputSchema = TemplateSchema(config)
	workflow.Description = "ComfyUI 工作流 " + strings.TrimSuffix(pathpkg.Base(workflowPath), pathpkg.Ext(workflowPath))
	if workflow.InputSchema != nil && len(workflow.InputSchema.Required) > 0 {
		workflow.Description += "，必填参数为 " + strings.Join(workflow.InputSchema.Required, "、")
	}
	if len([]rune(workflow.Description)) > 500 {
		workflow.Description = string([]rune(workflow.Description)[:500])
	}
	return workflow
}

func validAPIWorkflow(value map[string]any) bool {
	if len(value) == 0 {
		return false
	}
	for _, rawNode := range value {
		node, ok := rawNode.(map[string]any)
		if !ok {
			return false
		}
		classType, hasClassType := node["class_type"].(string)
		_, hasInputs := node["inputs"].(map[string]any)
		if !hasClassType || strings.TrimSpace(classType) == "" || !hasInputs {
			return false
		}
	}
	return true
}

// Names belong to the Client. Keep relative folders as namespaces so that
// different deployment profiles do not accidentally share a pipeline.
func workflowName(path string) string {
	var slug strings.Builder
	slug.WriteString("comfyui")
	sep := true
	for _, c := range strings.ToLower(strings.TrimSuffix(path, pathpkg.Ext(path))) {
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') {
			if sep {
				slug.WriteByte('-')
			}
			sep = false
			slug.WriteRune(c)
		} else {
			sep = true
		}
	}
	if slug.Len() == len("comfyui") || slug.Len() > 64 {
		return fmt.Sprintf("comfyui-workflow-%x", sha256.Sum256([]byte(path)))[:34]
	}
	return slug.String()
}
