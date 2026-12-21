// Package resource contains private Client configuration. Never send this type to the Server.
package resource

import "mahoujin/contracts/model"

type Resource struct {
	ID, Name, Provider, BaseURL                string
	ComfyKeyEnv, TokenEnv                      string
	Pipelines                                  []string
	Kinds                                      []model.PipelineKind
	Capacity                                   int
	AutoPipelines, Enabled, AllowWorkflowWrite bool
	AllowFileUpload                            *bool
}
