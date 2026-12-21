// Package resource contains private Client configuration. Never send this type to the Server.
package resource

import "mahoujin/contracts/model"

type Resource struct {
	ID, Name, Provider, BaseURL string
	ComfyKeyEnv, TokenEnv       string

	Definitions            []model.PipelineInput
	Kinds                  []model.PipelineKind
	Capacity               int
	AutoPipelines, Enabled bool
	AllowFileUpload        *bool
}
