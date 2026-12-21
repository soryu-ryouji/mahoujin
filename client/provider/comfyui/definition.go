package comfyui

import (
	"encoding/json"

	"mahoujin/contracts/model"
	"mahoujin/contracts/provider"
)

func Definition(driver provider.Provider) provider.Definition {
	return provider.Definition{
		Descriptor: provider.Descriptor{ID: model.ProviderComfyUI, Label: "ComfyUI", Target: provider.Host,
			Kinds: []model.PipelineKind{model.PipelineKindImage, model.PipelineKind3D, model.PipelineKindAudio}},
		Driver: driver, ValidateConfig: ValidateConfig,
		ValidateInput: func(config, input json.RawMessage) error { _, err := ExpandWorkflow(config, input); return err },
	}
}
