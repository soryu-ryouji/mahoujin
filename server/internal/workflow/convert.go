// Package workflow converts ComfyUI UI-format workflows into the API format
// accepted by /prompt. It is intentionally conservative: unsupported features
// are reported instead of being silently mis-converted.
package workflow

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// ObjectInfo is the subset of ComfyUI /object_info needed for validation.
type ObjectInfo struct {
	Input struct {
		Required map[string]json.RawMessage `json:"required"`
		Optional map[string]json.RawMessage `json:"optional"`
	} `json:"input"`
}

// Result is a converted API workflow plus diagnostics.
type Result struct {
	Workflow  map[string]any
	Warnings  []string
	Converted int
	Skipped   []string
}

type uiWorkflow struct {
	Nodes []uiNode `json:"nodes"`
	Links [][]any  `json:"links"`
}

type uiNode struct {
	ID                 int            `json:"id"`
	Type               string         `json:"type"`
	Mode               int            `json:"mode"`
	Inputs             []uiInput      `json:"inputs"`
	WidgetsValues      []any          `json:"widgets_values"`
	WidgetsValuesNamed map[string]any `json:"widgets_values_named"`
}

type uiInput struct {
	Name string `json:"name"`
	Type string `json:"type"`
	Link *int   `json:"link"`
}

type uiLink struct {
	ID         int
	OriginID   int
	OriginSlot int
	TargetID   int
	TargetSlot int
}

var frontendOnlyTypes = map[string]bool{
	"Note":          true,
	"MarkdownNote":  true,
	"Reroute":       true,
	"PrimitiveNode": true,
}

var frontendOnlyWidgets = map[string]bool{
	"control_after_generate": true,
}

type converter struct {
	nodes map[int]uiNode
	links map[int]uiLink
	info  map[string]ObjectInfo
}

// ConvertUI converts a UI-format workflow. An empty objectInfo disables input
// filtering; otherwise widget values are matched against the node definition.
func ConvertUI(data []byte, objectInfo map[string]ObjectInfo) (Result, error) {
	var ui uiWorkflow
	if err := json.Unmarshal(data, &ui); err != nil {
		return Result{}, fmt.Errorf("解析 UI workflow: %w", err)
	}
	if len(ui.Nodes) == 0 {
		return Result{}, fmt.Errorf("UI workflow 没有 nodes")
	}
	c := &converter{
		nodes: make(map[int]uiNode, len(ui.Nodes)),
		links: make(map[int]uiLink, len(ui.Links)),
		info:  objectInfo,
	}
	for _, node := range ui.Nodes {
		if node.ID == 0 {
			return Result{}, fmt.Errorf("节点缺少 id: %q", node.Type)
		}
		if _, exists := c.nodes[node.ID]; exists {
			return Result{}, fmt.Errorf("节点 id %d 重复", node.ID)
		}
		c.nodes[node.ID] = node
	}
	for _, raw := range ui.Links {
		link, err := parseLink(raw)
		if err != nil {
			return Result{}, err
		}
		c.links[link.ID] = link
	}

	result := Result{Workflow: make(map[string]any, len(ui.Nodes))}
	for _, node := range ui.Nodes {
		if frontendOnlyTypes[node.Type] {
			result.Skipped = append(result.Skipped, fmt.Sprintf("%d:%s", node.ID, node.Type))
			continue
		}
		if node.Mode != 0 {
			return Result{}, fmt.Errorf("节点 %d %s 的 mode=%d，暂不支持 mute/bypass 工作流；请在 ComfyUI 中导出 API Format", node.ID, node.Type, node.Mode)
		}
		if strings.TrimSpace(node.Type) == "" {
			return Result{}, fmt.Errorf("节点 %d 缺少 type", node.ID)
		}
		inputs, warnings, err := c.nodeInputs(node)
		if err != nil {
			return Result{}, err
		}
		result.Warnings = append(result.Warnings, warnings...)
		result.Workflow[strconv.Itoa(node.ID)] = map[string]any{
			"class_type": node.Type,
			"inputs":     inputs,
		}
		result.Converted++
	}
	if len(c.info) == 0 {
		result.Warnings = append(result.Warnings, "未提供 object_info，widgets 未做输入名校验")
	}
	sort.Strings(result.Warnings)
	return result, nil
}

func (c *converter) nodeInputs(node uiNode) (map[string]any, []string, error) {
	inputs := make(map[string]any, len(node.WidgetsValuesNamed)+len(node.Inputs))
	warnings := []string{}
	allowed, known := c.allowedInputs(node.Type)
	if known && len(node.WidgetsValuesNamed) == 0 && len(node.WidgetsValues) > 0 {
		return nil, nil, fmt.Errorf("节点 %d %s 缺少 widgets_values_named（旧版 UI Format）；请从 ComfyUI 导出 API Format", node.ID, node.Type)
	}
	keys := make([]string, 0, len(node.WidgetsValuesNamed))
	for key := range node.WidgetsValuesNamed {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if frontendOnlyWidgets[key] {
			continue
		}
		if !known || allowed[key] || matchesDynamicInput(key, allowed) {
			inputs[key] = node.WidgetsValuesNamed[key]
			continue
		}
		warnings = append(warnings, fmt.Sprintf("节点 %d %s 舍弃了未知输入 %s", node.ID, node.Type, key))
	}
	for _, input := range node.Inputs {
		if input.Link == nil {
			continue
		}
		originID, slot, primitive, isPrimitive, err := c.resolveLink(*input.Link, map[int]bool{})
		if err != nil {
			return nil, nil, err
		}
		if isPrimitive {
			inputs[input.Name] = primitive
			continue
		}
		inputs[input.Name] = []any{strconv.Itoa(originID), slot}
	}
	return inputs, warnings, nil
}

func (c *converter) allowedInputs(classType string) (map[string]bool, bool) {
	info, ok := c.info[classType]
	if !ok {
		return nil, false
	}
	allowed := make(map[string]bool, len(info.Input.Required)+len(info.Input.Optional))
	for name := range info.Input.Required {
		allowed[name] = true
	}
	for name := range info.Input.Optional {
		allowed[name] = true
	}
	return allowed, true
}

func matchesDynamicInput(key string, allowed map[string]bool) bool {
	for name := range allowed {
		if strings.HasPrefix(key, name+".") {
			return true
		}
	}
	return false
}

func (c *converter) resolveLink(linkID int, seen map[int]bool) (int, int, any, bool, error) {
	if seen[linkID] {
		return 0, 0, nil, false, fmt.Errorf("link %d 出现循环", linkID)
	}
	seen[linkID] = true
	link, ok := c.links[linkID]
	if !ok {
		return 0, 0, nil, false, fmt.Errorf("找不到 link %d", linkID)
	}
	origin, ok := c.nodes[link.OriginID]
	if !ok {
		return 0, 0, nil, false, fmt.Errorf("link %d 的源节点 %d 不存在", linkID, link.OriginID)
	}
	switch origin.Type {
	case "Reroute":
		next := firstLinkedInput(origin)
		if next == nil {
			return 0, 0, nil, false, fmt.Errorf("Reroute 节点 %d 没有输入", origin.ID)
		}
		return c.resolveLink(*next, seen)
	case "PrimitiveNode":
		value, err := primitiveValue(origin)
		if err != nil {
			return 0, 0, nil, false, err
		}
		return 0, 0, value, true, nil
	case "Note", "MarkdownNote":
		return 0, 0, nil, false, fmt.Errorf("link %d 指向注释节点 %d", linkID, origin.ID)
	default:
		if origin.Mode != 0 {
			return 0, 0, nil, false, fmt.Errorf("link %d 的源节点 %d 处于 mode=%d", linkID, origin.ID, origin.Mode)
		}
		return origin.ID, link.OriginSlot, nil, false, nil
	}
}

func firstLinkedInput(node uiNode) *int {
	for _, input := range node.Inputs {
		if input.Link != nil {
			return input.Link
		}
	}
	return nil
}

func primitiveValue(node uiNode) (any, error) {
	if len(node.WidgetsValues) > 0 {
		return node.WidgetsValues[0], nil
	}
	keys := make([]string, 0, len(node.WidgetsValuesNamed))
	for key := range node.WidgetsValuesNamed {
		keys = append(keys, key)
	}
	if len(keys) == 0 {
		return nil, fmt.Errorf("PrimitiveNode %d 没有值", node.ID)
	}
	sort.Strings(keys)
	return node.WidgetsValuesNamed[keys[0]], nil
}

func parseLink(raw []any) (uiLink, error) {
	if len(raw) < 5 {
		return uiLink{}, fmt.Errorf("link 格式无效: %v", raw)
	}
	id, err := toInt(raw[0])
	if err != nil {
		return uiLink{}, fmt.Errorf("link id 无效: %w", err)
	}
	originID, err := toInt(raw[1])
	if err != nil {
		return uiLink{}, fmt.Errorf("link %d 的源节点无效: %w", id, err)
	}
	originSlot, err := toInt(raw[2])
	if err != nil {
		return uiLink{}, fmt.Errorf("link %d 的源槽无效: %w", id, err)
	}
	targetID, err := toInt(raw[3])
	if err != nil {
		return uiLink{}, fmt.Errorf("link %d 的目标节点无效: %w", id, err)
	}
	targetSlot, err := toInt(raw[4])
	if err != nil {
		return uiLink{}, fmt.Errorf("link %d 的目标槽无效: %w", id, err)
	}
	return uiLink{ID: id, OriginID: originID, OriginSlot: originSlot, TargetID: targetID, TargetSlot: targetSlot}, nil
}

func toInt(value any) (int, error) {
	switch typed := value.(type) {
	case float64:
		return int(typed), nil
	case int:
		return typed, nil
	case json.Number:
		parsed, err := strconv.Atoi(string(typed))
		return parsed, err
	case string:
		return strconv.Atoi(typed)
	default:
		return 0, fmt.Errorf("不是整数: %v", value)
	}
}
