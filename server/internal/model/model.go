package model

import (
	"encoding/json"
	"time"
)

type Provider string

const (
	ProviderComfyUI Provider = "comfyui"
	ProviderYuE2    Provider = "yue2" // Historical records only; never schedule new work.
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

type JobStatus string

const (
	JobQueued    JobStatus = "queued"
	JobRunning   JobStatus = "running"
	JobSucceeded JobStatus = "succeeded"
	JobFailed    JobStatus = "failed"
	JobCancelled JobStatus = "cancelled"
)

// Terminal 表示任务已结束，状态不会再变化。
func (s JobStatus) Terminal() bool {
	return s == JobSucceeded || s == JobFailed || s == JobCancelled
}

// Node is a generation resource reported by a mahoujin-client. BaseURL points
// at the client agent proxy; LocalURL is the address the client itself uses.
type Node struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Provider   Provider `json:"provider"`
	BaseURL    string   `json:"baseUrl"`
	LocalURL   string   `json:"localUrl"`
	HostID     string   `json:"hostId"`
	ClientID   string   `json:"clientId"`
	ResourceID string   `json:"resourceId"`
	AgentURL   string   `json:"agentUrl"`
	// Pipelines is the effective schedulable set: manual declarations plus
	// auto-discovered pipelines when AutoPipelines is enabled.
	Pipelines              []string   `json:"pipelines"`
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
	Name        string          `json:"name"`
	Kind        PipelineKind    `json:"kind"`
	Provider    Provider        `json:"provider"`
	Description string          `json:"description"`
	Config      json.RawMessage `json:"config"`
	CreatedAt   time.Time       `json:"createdAt"`
	UpdatedAt   time.Time       `json:"updatedAt"`
}

type PipelineInput struct {
	Name        string          `json:"name"`
	Kind        PipelineKind    `json:"kind"`
	Provider    Provider        `json:"provider"`
	Description string          `json:"description"`
	Config      json.RawMessage `json:"config"`
}

type PipelineSource struct {
	Provider Provider `json:"provider"`
	NodeID   string   `json:"nodeId"`
	Path     string   `json:"path"`
}

type DiscoveredModel struct {
	Kind       string   `json:"kind"`
	Names      []string `json:"names"`
	NodeTypes  []string `json:"nodeTypes"`
	InputNames []string `json:"inputNames"`
}

type DiscoveredWorkflow struct {
	Name         string          `json:"name"`
	Path         string          `json:"path"`
	Format       string          `json:"format"`
	Executable   bool            `json:"executable"`
	Pipeline     string          `json:"pipeline,omitempty"`
	ImportStatus string          `json:"importStatus"`
	Message      string          `json:"message,omitempty"`
	Config       json.RawMessage `json:"-"`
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
	System    *NodeSystemStats     `json:"system"`
	Models    []DiscoveredModel    `json:"models"`
	Workflows []DiscoveredWorkflow `json:"workflows"`
	Warnings  []string             `json:"warnings"`
}

type GPUMetrics struct {
	Index       int      `json:"index"`
	Name        string   `json:"name"`
	Utilization *float64 `json:"utilization"`
	MemoryTotal int64    `json:"memoryTotal"`
	MemoryUsed  int64    `json:"memoryUsed"`
	MemoryFree  int64    `json:"memoryFree"`
	Temperature *float64 `json:"temperature"`
}

// SystemMetrics is the host-level load a client reports alongside its GPUs.
// CPUUtilization is nil when the client cannot sample or has no previous
// sample yet.
type SystemMetrics struct {
	CPUUtilization *float64 `json:"cpuUtilization"`
	MemoryTotal    int64    `json:"memoryTotal"`
	MemoryUsed     int64    `json:"memoryUsed"`
}

// ClientResource is declared by the client configuration. The server turns
// each entry into a schedulable Node and routes requests through AgentURL.
type ClientResource struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Provider      Provider `json:"provider"`
	BaseURL       string   `json:"baseUrl"`
	Pipelines     []string `json:"pipelines"`
	AutoPipelines bool     `json:"autoPipelines"`
	Enabled       bool     `json:"enabled"`
}

type ClientHeartbeat struct {
	ClientID  string           `json:"clientId"`
	HostID    string           `json:"hostId"`
	AgentURL  string           `json:"agentUrl"`
	System    *SystemMetrics   `json:"system"`
	GPUs      []GPUMetrics     `json:"gpus"`
	Resources []ClientResource `json:"resources"`
}

// ClientMonitor is the latest heartbeat snapshot kept in memory. It is keyed
// by clientId because several clients may share one hostId.
type ClientMonitor struct {
	ClientID   string           `json:"clientId"`
	HostID     string           `json:"hostId"`
	AgentURL   string           `json:"agentUrl"`
	PeerIP     string           `json:"peerIp"`
	ReceivedAt time.Time        `json:"receivedAt"`
	Stale      bool             `json:"stale"`
	System     *SystemMetrics   `json:"system"`
	GPUs       []GPUMetrics     `json:"gpus"`
	Resources  []ClientResource `json:"resources"`
}

// ClientResourceStatus combines a client-declared resource with the state the
// server currently knows about it.
type ClientResourceStatus struct {
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	Provider        Provider `json:"provider"`
	Pipelines       []string `json:"pipelines"`
	AutoPipelines   bool     `json:"autoPipelines"`
	Enabled         bool     `json:"enabled"`
	Health          Health   `json:"health"`
	Blocked         bool     `json:"blocked"`
	StatusMessage   string   `json:"statusMessage"`
	Busy            bool     `json:"busy"`
	RunningPipeline string   `json:"runningPipeline"`
}

// ClientView is the API view of one mahoujin-client: liveness, declared
// resources, pipeline coverage and the GPU usage it reports.
type ClientView struct {
	ClientID      string                 `json:"clientId"`
	HostID        string                 `json:"hostId"`
	AgentURL      string                 `json:"agentUrl"`
	PeerIP        string                 `json:"peerIp"`
	Online        bool                   `json:"online"`
	Stale         bool                   `json:"stale"`
	LastHeartbeat *time.Time             `json:"lastHeartbeat"`
	System        *SystemMetrics         `json:"system"`
	GPUs          []GPUMetrics           `json:"gpus"`
	Resources     []ClientResourceStatus `json:"resources"`
	ResourceCount int                    `json:"resourceCount"`
	PipelineCount int                    `json:"pipelineCount"`
	RunningJobs   int                    `json:"runningJobs"`
}

type Artifact struct {
	ID        string    `json:"id"`
	JobID     string    `json:"jobId"`
	Name      string    `json:"name"`
	MediaType string    `json:"mediaType"`
	Size      int64     `json:"size"`
	URL       string    `json:"url"`
	CreatedAt time.Time `json:"createdAt"`
}

type Job struct {
	ID             string          `json:"id"`
	IdempotencyKey string          `json:"idempotencyKey"`
	Pipeline       string          `json:"pipeline"`
	Kind           PipelineKind    `json:"kind"`
	Provider       Provider        `json:"provider"`
	Input          json.RawMessage `json:"input"`
	Status         JobStatus       `json:"status"`
	Attempt        int             `json:"attempt"`
	MaxAttempts    int             `json:"maxAttempts"`
	NodeID         string          `json:"nodeId"`
	HostID         string          `json:"hostId"`
	RemoteJobID    string          `json:"remoteJobId"`
	Error          string          `json:"error"`
	CreatedAt      time.Time       `json:"createdAt"`
	UpdatedAt      time.Time       `json:"updatedAt"`
	StartedAt      *time.Time      `json:"startedAt"`
	FinishedAt     *time.Time      `json:"finishedAt"`
	Artifacts      []Artifact      `json:"artifacts"`
}

type JobInput struct {
	Pipeline    string          `json:"pipeline"`
	Input       json.RawMessage `json:"input"`
	MaxAttempts int             `json:"maxAttempts"`
}

type NodeSummary struct {
	Total   int `json:"total"`
	Online  int `json:"online"`
	Offline int `json:"offline"`
	Busy    int `json:"busy"`
}

type JobSummary struct {
	Queued    int `json:"queued"`
	Running   int `json:"running"`
	Succeeded int `json:"succeeded"`
	Failed    int `json:"failed"`
	Cancelled int `json:"cancelled"`
}

type HostSummary struct {
	Total int `json:"total"`
	Busy  int `json:"busy"`
}

type ClientSummary struct {
	Total  int `json:"total"`
	Online int `json:"online"`
}

type Summary struct {
	Nodes   NodeSummary   `json:"nodes"`
	Jobs    JobSummary    `json:"jobs"`
	Hosts   HostSummary   `json:"hosts"`
	Clients ClientSummary `json:"clients"`
}
