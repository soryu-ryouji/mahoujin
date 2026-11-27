package api

import (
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
	return kind == model.PipelineKindImage || kind == model.PipelineKindAudio || kind == model.PipelineKind3D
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
	if input.Provider == model.ProviderComfyUI && input.Kind != model.PipelineKindImage && input.Kind != model.PipelineKind3D {
		return input, invalid("ComfyUI Provider 仅支持 image 或 3d 管线")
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

func normalizeResourceBaseURL(value string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(value))
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.User != nil {
		return "", invalid("资源 baseUrl 必须是有效的 HTTP(S) 地址，且不能包含用户信息")
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", invalid("资源 baseUrl 不能包含查询参数或片段")
	}
	return strings.TrimRight(parsed.String(), "/"), nil
}
