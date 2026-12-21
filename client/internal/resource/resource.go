// Package resource contains private Client configuration. Never send this type to the Server.
package resource

import "mahoujin/contracts/model"

// Start is an optional, local-only program invocation, never a worker operation.
type Start struct {
	Command []string
	Dir     string
}

type Resource struct {
	ID, Name, Provider, BaseURL string
	ComfyKeyEnv, TokenEnv       string
	Start                       *Start `json:"-"`

	Definitions            []model.PipelineInput
	Kinds                  []model.PipelineKind
	Capacity               int
	AutoPipelines, Enabled bool
	AllowFileUpload        *bool
}
