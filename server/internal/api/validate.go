package api

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"mahoujin/server/internal/model"
)

type validationError struct{ message string }

func (e *validationError) Error() string { return e.message }

func invalid(format string, args ...any) error {
	return &validationError{message: fmt.Sprintf(format, args...)}
}

var namePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$`)

func (a *API) validatePipeline(ctx context.Context, input model.PipelineInput, discovered bool) (model.PipelineInput, error) {
	input.Name = strings.TrimSpace(input.Name)
	input.Description = strings.TrimSpace(input.Description)
	if !namePattern.MatchString(input.Name) {
		return input, invalid("管线名称需为 1-64 位字母、数字、点、下划线或连字符")
	}
	if len(input.Config) == 0 || !json.Valid(input.Config) {
		return input, invalid("config 必须是有效 JSON")
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(input.Config, &object); err != nil || object == nil {
		return input, invalid("config 必须是 JSON 对象")
	}
	required, err := a.scheduler.Providers().Validate(ctx, input, discovered)
	if err != nil {
		return input, invalid("%s", err)
	}
	if required != nil {
		if input.InputSchema == nil {
			input.InputSchema = required
		} else {
			for _, name := range required.Required {
				if !slices.Contains(input.InputSchema.Required, name) {
					input.InputSchema.Required = append(input.InputSchema.Required, name)
				}
			}
		}
	}
	if err := input.InputSchema.Check(); err != nil {
		return input, invalid("%s", err)
	}
	if err := model.CheckOutputs(input.Outputs); err != nil {
		return input, invalid("%s", err)
	}
	if len([]rune(input.Description)) > 500 {
		return input, invalid("管线描述不能超过 500 个字符")
	}
	return input, nil
}
