package comfyui

import (
	"encoding/json"
	"slices"

	"mahoujin/contracts/model"
	"mahoujin/contracts/provider"
)

func Definition(driver provider.Provider) provider.Definition {
	return provider.Definition{
		Descriptor: provider.Descriptor{ID: model.ProviderComfyUI, Label: "ComfyUI", Target: provider.Host,
			Kinds: []model.PipelineKind{model.PipelineKindImage, model.PipelineKind3D, model.PipelineKindAudio}},
		Driver: driver, ValidateConfig: ValidateConfig,
		ValidateInput: func(config, input json.RawMessage) error { _, err := ExpandWorkflow(config, input); return err },
		Schema:        TemplateSchema,
	}
}

// Infer only names, never guess types from the text of a placeholder.
func TemplateSchema(config json.RawMessage) *model.InputSchema {
	var c pipelineConfig
	if json.Unmarshal(config, &c) != nil {
		return nil
	}
	value, err := decodeJSON(c.Workflow)
	if err != nil {
		return nil
	}
	names := map[string]bool{}
	var visit func(any)
	visit = func(v any) {
		switch x := v.(type) {
		case map[string]any:
			for _, child := range x {
				visit(child)
			}
		case []any:
			for _, child := range x {
				visit(child)
			}
		case string:
			for _, m := range embeddedPlaceholder.FindAllStringSubmatch(x, -1) {
				names[m[1]] = true
			}
		}
	}
	visit(value)
	s := &model.InputSchema{Type: "object"}
	for k := range names {
		s.Required = append(s.Required, k)
	}
	slices.Sort(s.Required)
	return s
}
