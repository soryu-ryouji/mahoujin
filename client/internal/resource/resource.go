// Package resource contains private Client configuration. Never send this type to the Server.
package resource

import "mahoujin/contracts/model"

// Start is an optional, local-only program invocation, never a worker operation.
type Start struct {
	Command []string
	Dir     string
}

// Sync is opt-in: only explicitly listed files can be served and only
// locally trusted sources may install bundles into this ComfyUI root.
type Sync struct {
	Root       string   `toml:"root"`
	KeyEnv     string   `toml:"key_env"`
	AcceptFrom []string `toml:"accept_from"`
	Bundles    []Bundle `toml:"bundles"`
}

type Bundle struct {
	Name      string   `toml:"name"`
	Version   string   `toml:"version"`
	Pipelines []string `toml:"pipelines"`
	Files     []string `toml:"files"`
}

type Resource struct {
	Sync                        *Sync `json:"-"`
	ID, Name, Provider, BaseURL string
	ComfyKeyEnv, TokenEnv       string
	Start                       *Start `json:"-"`

	Definitions            []model.PipelineInput
	Kinds                  []model.PipelineKind
	Capacity               int
	AutoPipelines, Enabled bool
	AllowFileUpload        *bool
}
