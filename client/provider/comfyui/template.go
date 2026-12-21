package comfyui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strings"

	"mahoujin/contracts/model"
)

type pipelineConfig struct {
	Workflow json.RawMessage `json:"workflow"`
}

var exactPlaceholder = regexp.MustCompile("^" + model.ComfyUIPlaceholder + "$")
var embeddedPlaceholder = regexp.MustCompile(model.ComfyUIPlaceholder)

func ValidateConfig(configJSON json.RawMessage) error {
	var config pipelineConfig
	if err := json.Unmarshal(configJSON, &config); err != nil {
		return fmt.Errorf("解析 ComfyUI 管线配置: %w", err)
	}
	workflowValue, err := decodeJSON(config.Workflow)
	if err != nil {
		return fmt.Errorf("解析 ComfyUI workflow: %w", err)
	}
	workflow, ok := workflowValue.(map[string]any)
	if !ok || len(workflow) == 0 {
		return fmt.Errorf("ComfyUI workflow 必须是非空对象")
	}
	return nil
}

func ExpandWorkflow(configJSON, inputJSON []byte) (json.RawMessage, error) {
	var config pipelineConfig
	if err := json.Unmarshal(configJSON, &config); err != nil {
		return nil, fmt.Errorf("解析 ComfyUI 管线配置: %w", err)
	}
	workflowValue, err := decodeJSON(config.Workflow)
	if err != nil {
		return nil, fmt.Errorf("解析 ComfyUI workflow: %w", err)
	}
	workflow, ok := workflowValue.(map[string]any)
	if !ok || len(workflow) == 0 {
		return nil, fmt.Errorf("ComfyUI workflow 必须是非空对象")
	}
	inputValue, err := decodeJSON(inputJSON)
	if err != nil {
		return nil, fmt.Errorf("解析任务 input: %w", err)
	}
	input, ok := inputValue.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("任务 input 必须是 JSON 对象")
	}
	expanded, err := expandValue(workflow, input)
	if err != nil {
		return nil, err
	}
	result, err := json.Marshal(expanded)
	if err != nil {
		return nil, fmt.Errorf("编码 ComfyUI workflow: %w", err)
	}
	return result, nil
}

func decodeJSON(data []byte) (any, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return nil, fmt.Errorf("只能包含一个 JSON 值")
	}
	return value, nil
}

func expandValue(value any, input map[string]any) (any, error) {
	switch typed := value.(type) {
	case map[string]any:
		result := make(map[string]any, len(typed))
		for key, child := range typed {
			expanded, err := expandValue(child, input)
			if err != nil {
				return nil, fmt.Errorf("字段 %s: %w", key, err)
			}
			result[key] = expanded
		}
		return result, nil
	case []any:
		result := make([]any, len(typed))
		for index, child := range typed {
			expanded, err := expandValue(child, input)
			if err != nil {
				return nil, fmt.Errorf("数组索引 %d: %w", index, err)
			}
			result[index] = expanded
		}
		return result, nil
	case string:
		if match := exactPlaceholder.FindStringSubmatch(typed); match != nil {
			replacement, ok := input[match[1]]
			if !ok {
				return nil, fmt.Errorf("缺少模板参数 %s", match[1])
			}
			return replacement, nil
		}
		var replacementErr error
		result := embeddedPlaceholder.ReplaceAllStringFunc(typed, func(placeholder string) string {
			name := embeddedPlaceholder.FindStringSubmatch(placeholder)[1]
			replacement, ok := input[name]
			if !ok {
				replacementErr = fmt.Errorf("缺少模板参数 %s", name)
				return ""
			}
			switch scalar := replacement.(type) {
			case string:
				return scalar
			case json.Number:
				return scalar.String()
			case bool:
				return fmt.Sprintf("%t", scalar)
			default:
				replacementErr = fmt.Errorf("嵌入字符串的参数 %s 必须是字符串、数字或布尔值", name)
				return ""
			}
		})
		if replacementErr != nil {
			return nil, replacementErr
		}
		if strings.Contains(result, "\x00") {
			return nil, fmt.Errorf("模板结果包含非法空字符")
		}
		return result, nil
	default:
		return value, nil
	}
}
