package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"mahoujin/server/internal/model"
	"mahoujin/server/internal/provider/comfyui"
)

type validationError struct{ message string }

func (e *validationError) Error() string { return e.message }

func invalid(format string, args ...any) error {
	return &validationError{message: fmt.Sprintf(format, args...)}
}

var namePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$`)

func validProvider(provider model.Provider) bool {
	return provider == model.ProviderComfyUI || provider == model.ProviderYuE2
}

func validKind(kind model.PipelineKind) bool {
	return kind == model.PipelineKindImage || kind == model.PipelineKindAudio
}

func validatePipeline(input model.PipelineInput) (model.PipelineInput, error) {
	input.Name = strings.TrimSpace(input.Name)
	input.Description = strings.TrimSpace(input.Description)
	if !namePattern.MatchString(input.Name) {
		return input, invalid("管线名称需为 1-64 位字母、数字、点、下划线或连字符")
	}
	if !validProvider(input.Provider) {
		return input, invalid("不支持的 Provider: %s", input.Provider)
	}
	if !validKind(input.Kind) {
		return input, invalid("不支持的管线类型: %s", input.Kind)
	}
	if input.Provider == model.ProviderComfyUI && input.Kind != model.PipelineKindImage {
		return input, invalid("首版 ComfyUI Provider 仅支持 image 管线")
	}
	if input.Provider == model.ProviderYuE2 && input.Kind != model.PipelineKindAudio {
		return input, invalid("YuE2 Provider 仅支持 audio 管线")
	}
	if len(input.Config) == 0 || !json.Valid(input.Config) {
		return input, invalid("config 必须是有效 JSON")
	}
	var object map[string]any
	if err := json.Unmarshal(input.Config, &object); err != nil || object == nil {
		return input, invalid("config 必须是 JSON 对象")
	}
	if input.Provider == model.ProviderComfyUI {
		if err := comfyui.ValidateConfig(input.Config); err != nil {
			return input, invalid("%s", err.Error())
		}
	}
	if len(input.Description) > 500 {
		return input, invalid("管线描述不能超过 500 个字符")
	}
	return input, nil
}

func (a *API) validateNode(ctx context.Context, input model.NodeInput) (model.NodeInput, error) {
	input.Name = strings.TrimSpace(input.Name)
	input.HostID = strings.TrimSpace(input.HostID)
	if input.Name == "" || len([]rune(input.Name)) > 100 {
		return input, invalid("节点名称不能为空且不能超过 100 个字符")
	}
	if !validProvider(input.Provider) {
		return input, invalid("不支持的 Provider: %s", input.Provider)
	}
	if !namePattern.MatchString(input.HostID) {
		return input, invalid("hostId 需为 1-64 位字母、数字、点、下划线或连字符")
	}
	parsed, err := url.Parse(strings.TrimSpace(input.BaseURL))
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.User != nil {
		return input, invalid("baseUrl 必须是有效的 HTTP(S) 地址，且不能包含用户信息")
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" {
		return input, invalid("baseUrl 不能包含查询参数或片段")
	}
	input.BaseURL = strings.TrimRight(parsed.String(), "/")
	seen := map[string]bool{}
	for index, name := range input.Pipelines {
		name = strings.TrimSpace(name)
		if seen[name] {
			return input, invalid("节点重复关联管线 %s", name)
		}
		seen[name] = true
		pipeline, err := a.store.GetPipeline(ctx, name)
		if err != nil {
			return input, invalid("节点关联的管线 %s 不存在", name)
		}
		if pipeline.Provider != input.Provider {
			return input, invalid("节点 Provider 与管线 %s 不匹配", name)
		}
		input.Pipelines[index] = name
	}
	if input.Pipelines == nil {
		input.Pipelines = []string{}
	}
	return input, nil
}
