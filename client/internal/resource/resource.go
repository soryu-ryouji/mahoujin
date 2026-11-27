// Package resource defines the generation resources a mahoujin-client owns.
package resource

// Resource is a local generation service the client exposes to the server
// through its agent proxy. JSON field names follow the heartbeat contract.
type Resource struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Provider      string   `json:"provider"`
	BaseURL       string   `json:"baseUrl"`
	Pipelines     []string `json:"pipelines"`
	AutoPipelines bool     `json:"autoPipelines"`
	Enabled       bool     `json:"enabled"`
}
