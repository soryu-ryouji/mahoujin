// Package resource holds the local execution state derived from the Server profile. Never send this type to the Server.
package resource

import (
	"mahoujin/contracts/bundle"
	"mahoujin/contracts/model"
)

// Start is an optional, local-only program invocation, never a worker operation.
type Start struct {
	Command []string
	Dir     string
}

// Sync is derived from the authenticated profile and local trust settings.
type Sync struct {
	Bootstrap     *bundle.Bootstrap
	Root, KeyEnv  string
	TrustedCode   bool
	ShareCache    bool
	AcceptFrom    []string
	RuntimeSHA256 string
	PluginPins    bundle.PluginPins
	PluginPython  string
}

type Resource struct {
	Sync                        *Sync `json:"-"`
	ID, Name, Provider, BaseURL string
	ComfyKeyEnv, TokenEnv       string
	Start                       *Start `json:"-"`

	Definitions     []model.PipelineInput
	Kinds           []model.PipelineKind
	Capacity        int
	Enabled         bool
	AllowFileUpload *bool
}
