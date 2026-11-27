package workflow

import (
	"encoding/json"
	"fmt"
	"strings"
)

// ValidateAPI checks the top-level shape of an API-format workflow without
// validating node inputs against a specific ComfyUI installation.
func ValidateAPI(data []byte) error {
	var nodes map[string]json.RawMessage
	if err := json.Unmarshal(data, &nodes); err != nil {
		return fmt.Errorf("workflow 必须是 JSON 对象: %w", err)
	}
	if len(nodes) == 0 {
		return fmt.Errorf("workflow 不能为空")
	}
	if raw, ok := nodes["nodes"]; ok {
		var list []json.RawMessage
		if json.Unmarshal(raw, &list) == nil {
			return fmt.Errorf("这是 UI Format workflow；请提交 API Format（节点 ID -> class_type/inputs）")
		}
	}
	for id, raw := range nodes {
		if strings.TrimSpace(id) == "" {
			return fmt.Errorf("workflow 包含空节点 ID")
		}
		var node struct {
			ClassType string          `json:"class_type"`
			Inputs    json.RawMessage `json:"inputs"`
		}
		if err := json.Unmarshal(raw, &node); err != nil {
			return fmt.Errorf("节点 %s 不是 JSON 对象: %w", id, err)
		}
		if strings.TrimSpace(node.ClassType) == "" {
			return fmt.Errorf("节点 %s 缺少 class_type", id)
		}
		if len(node.Inputs) == 0 {
			return fmt.Errorf("节点 %s 缺少 inputs", id)
		}
		var inputs map[string]json.RawMessage
		if err := json.Unmarshal(node.Inputs, &inputs); err != nil {
			return fmt.Errorf("节点 %s 的 inputs 必须是对象: %w", id, err)
		}
	}
	return nil
}
