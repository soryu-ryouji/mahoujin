package model

import (
	"encoding/json"
	"time"
)

type Provider string

const (
	ProviderComfyUI Provider = "comfyui"
)

type PipelineKind string

const (
	PipelineKindImage PipelineKind = "image"
	PipelineKindAudio PipelineKind = "audio"
	// PipelineKind3D 标记以 3D 文件（GLB/PLY/SPZ 等）为主要产物的 ComfyUI 管线。
	PipelineKind3D PipelineKind = "3d"
)

type Health string

const (
	HealthUnknown Health = "unknown"
	HealthOnline  Health = "online"
	HealthOffline Health = "offline"
)

// Node is a generation resource reported by a mahoujin-client. BaseURL points
// at a worker RPC endpoint on the server and at a private upstream inside a driver.
type Node struct {
	Capability Capability `json:"capability"`
	Binding    string     `json:"-"`

	Capacity int      `json:"capacity"`
	InUse    int      `json:"inUse"`
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Provider Provider `json:"provider"`
	BaseURL  string   `json:"baseUrl"`

	HostID     string `json:"hostId"`
	ClientID   string `json:"clientId"`
	ResourceID string `json:"resourceId"`
	WorkerURL  string `json:"workerUrl"`
	// Pipelines is the effective schedulable set: manual declarations plus
	// auto-discovered pipelines when AutoPipelines is enabled.
	Pipelines              []string   `json:"pipelines"`
	PublicationConflicts   []string   `json:"publicationConflicts,omitempty"`
	ManualPipelines        []string   `json:"manualPipelines"`
	DiscoveredPipelines    []string   `json:"discoveredPipelines"`
	AutoPipelines          bool       `json:"autoPipelines"`
	LastDiscoveryAttemptAt *time.Time `json:"lastDiscoveryAttemptAt"`
	LastDiscoveredAt       *time.Time `json:"lastDiscoveredAt"`
	DiscoveryError         string     `json:"discoveryError"`
	Enabled                bool       `json:"enabled"`
	Blocked                bool       `json:"blocked"`
	Health                 Health     `json:"health"`
	StatusMessage          string     `json:"statusMessage"`
	LastCheckedAt          *time.Time `json:"lastCheckedAt"`
	LastAssignedAt         *time.Time `json:"lastAssignedAt"`
	LastHeartbeatAt        *time.Time `json:"lastHeartbeatAt"`
	CreatedAt              time.Time  `json:"createdAt"`
	UpdatedAt              time.Time  `json:"updatedAt"`
}

type Pipeline struct {
	Revision    string          `json:"revision"`
	Name        string          `json:"name"`
	Kind        PipelineKind    `json:"kind"`
	Provider    Provider        `json:"provider"`
	Description string          `json:"description"`
	Config      json.RawMessage `json:"config"`
	InputSchema *InputSchema    `json:"inputSchema,omitempty"`
	Outputs     []Output        `json:"outputs,omitempty"`
	CreatedAt   time.Time       `json:"createdAt"`
	UpdatedAt   time.Time       `json:"updatedAt"`
}

// After the first accepted heartbeat only Name and Digest are needed.
type Publication struct {
	Name       string         `json:"name"`
	Digest     string         `json:"digest"`
	Definition *PipelineInput `json:"definition,omitempty"`
}

type PipelineInput struct {
	Name        string          `json:"name"`
	Kind        PipelineKind    `json:"kind"`
	Provider    Provider        `json:"provider"`
	Description string          `json:"description"`
	Config      json.RawMessage `json:"config"`
	InputSchema *InputSchema    `json:"inputSchema,omitempty"`
	Outputs     []Output        `json:"outputs,omitempty"`
}

type DiscoveredModel struct {
	Kind       string   `json:"kind"`
	Names      []string `json:"names"`
	NodeTypes  []string `json:"nodeTypes"`
	InputNames []string `json:"inputNames"`
}

type DiscoveredWorkflow struct {
	Description  string          `json:"description,omitempty"`
	Kind         PipelineKind    `json:"kind,omitempty"`
	Name         string          `json:"name"`
	Path         string          `json:"path"`
	Format       string          `json:"format"`
	Executable   bool            `json:"executable"`
	Pipeline     string          `json:"pipeline,omitempty"`
	ImportStatus string          `json:"importStatus"`
	Message      string          `json:"message,omitempty"`
	Config       json.RawMessage `json:"config,omitempty"`
	InputSchema  *InputSchema    `json:"inputSchema,omitempty"`
}

type NodeSystemStats struct {
	System      NodeSystemInfo   `json:"system"`
	Devices     []NodeDeviceInfo `json:"devices"`
	CollectedAt time.Time        `json:"collectedAt"`
}

type NodeSystemInfo struct {
	OS             string `json:"os"`
	RAMTotal       int64  `json:"ramTotal"`
	RAMFree        int64  `json:"ramFree"`
	ComfyUIVersion string `json:"comfyuiVersion"`
	PythonVersion  string `json:"pythonVersion"`
	PyTorchVersion string `json:"pytorchVersion"`
	EmbeddedPython bool   `json:"embeddedPython"`
}

type NodeDeviceInfo struct {
	Name           string   `json:"name"`
	Type           string   `json:"type"`
	Index          int      `json:"index"`
	VRAMTotal      int64    `json:"vramTotal"`
	VRAMFree       int64    `json:"vramFree"`
	TorchVRAMTotal int64    `json:"torchVramTotal"`
	TorchVRAMFree  int64    `json:"torchVramFree"`
	GPUUtilization *float64 `json:"gpuUtilization"`
}

type NodeDiscovery struct {
	WorkflowsComplete bool                 `json:"workflowsComplete,omitempty"`
	System            *NodeSystemStats     `json:"system"`
	Models            []DiscoveredModel    `json:"models"`
	Workflows         []DiscoveredWorkflow `json:"workflows"`
	Warnings          []string             `json:"warnings"`
}

// Capability is the public, credential-free provider catalog entry.
type Capability struct {
	ID         Provider        `json:"id"`
	Label      string          `json:"label"`
	Kinds      []PipelineKind  `json:"kinds"`
	Target     string          `json:"target"`
	Discovery  bool            `json:"discovery"`
	FileUpload bool            `json:"fileUpload"`
	Example    json.RawMessage `json:"example,omitempty"`
}

// ClientResource is declared by the client configuration. The server turns
// each entry into a schedulable Node and routes requests through WorkerURL.
type ClientResource struct {
	Publications  []Publication `json:"publications,omitempty"`
	Capability    Capability    `json:"capability"`
	Capacity      int           `json:"capacity"`
	Binding       string        `json:"binding"`
	ID            string        `json:"id"`
	Name          string        `json:"name"`
	Provider      Provider      `json:"provider"`
	Pipelines     []string      `json:"-"`
	Conflicts     []string      `json:"-"`
	AutoPipelines bool          `json:"autoPipelines"`
	Enabled       bool          `json:"enabled"`
}
