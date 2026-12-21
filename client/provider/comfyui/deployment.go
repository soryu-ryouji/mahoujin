package comfyui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"mahoujin/contracts/model"
)

// CheckDeployment never submits a prompt. Ask the running instance for its
// actual node registry and loader options after installing missing weights.
func CheckDeployment(ctx context.Context, baseURL string, defs []model.PipelineInput, requiredNodes ...string) error {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	body, err := NewClient().readRemote(ctx, model.Node{BaseURL: baseURL}, "/object_info", maxObjectInfoBytes)
	var registry map[string]objectInfoNode
	if err != nil || json.Unmarshal(body, &registry) != nil {
		return errors.New("无法读取 ComfyUI 节点列表")
	}
	for _, name := range requiredNodes {
		if _, ok := registry[name]; !ok {
			return fmt.Errorf("未加载插件节点 %.64s，请在空闲时重启 ComfyUI 并检查插件依赖后重试", name)
		}
	}
	for _, def := range defs {
		var cfg struct {
			Workflow map[string]struct {
				Class  string         `json:"class_type"`
				Inputs map[string]any `json:"inputs"`
			} `json:"workflow"`
		}
		if json.Unmarshal(def.Config, &cfg) != nil || len(cfg.Workflow) == 0 {
			return errors.New("需要 API Format 工作流")
		}
		for _, node := range cfg.Workflow {
			info, ok := registry[node.Class]
			if !ok {
				return fmt.Errorf("缺少 ComfyUI 节点 %.64s", node.Class)
			}
			for k, value := range node.Inputs {
				if !slices.Contains([]string{"ckpt_name", "clip_name", "unet_name", "vae_name", "lora_name", "bg_removal_name", "control_net_name"}, k) {
					continue
				}
				name, ok := value.(string)
				if !ok || strings.Contains(name, "{{") {
					continue
				}
				raw := info.Input.Required[k]
				if raw == nil {
					raw = info.Input.Optional[k]
				}
				options := stringOptions(raw)
				if len(options) == 0 {
					var tuple []json.RawMessage
					var spec struct {
						Options []string `json:"options"`
					}
					if json.Unmarshal(raw, &tuple) == nil && len(tuple) > 1 && json.Unmarshal(tuple[1], &spec) == nil {
						options = spec.Options
					}
				}
				if !slices.Contains(options, name) {
					return fmt.Errorf("ComfyUI 未识别模型 %.96s，请刷新或重启后重试", name)
				}
			}
		}
	}
	return nil
}

const maxObjectInfoBytes = 64 << 20

type objectInfoInput struct {
	Required map[string]json.RawMessage `json:"required"`
	Optional map[string]json.RawMessage `json:"optional"`
}

type objectInfoNode struct {
	Input objectInfoInput `json:"input"`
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
