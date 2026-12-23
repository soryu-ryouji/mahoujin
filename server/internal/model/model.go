package model

import (
	"encoding/json"
	"slices"
	"strings"
	"time"

	"mahoujin/contracts/bundle"
	shared "mahoujin/contracts/model"
	"mahoujin/contracts/release"
)

type Provider = shared.Provider
type PipelineKind = shared.PipelineKind
type Health = shared.Health
type Node = shared.Node
type Pipeline = shared.Pipeline
type PipelineInput = shared.PipelineInput
type Publication = shared.Publication
type Capability = shared.Capability
type InputSchema = shared.InputSchema
type Property = shared.Property
type Output = shared.Output

var CheckOutputs = shared.CheckOutputs

const ProviderComfyUI = shared.ProviderComfyUI
const PipelineKindImage = shared.PipelineKindImage
const PipelineKindAudio = shared.PipelineKindAudio
const PipelineKind3D = shared.PipelineKind3D
const HealthUnknown = shared.HealthUnknown
const HealthOnline = shared.HealthOnline
const HealthOffline = shared.HealthOffline

// Do not expose workflow graphs, provider configuration or worker addresses
// in the frequently refreshed Client catalog.
type CatalogEntry struct {
	Name            string            `json:"name"`
	Alias           string            `json:"alias,omitempty"`
	Provider        Provider          `json:"provider"`
	Kind            PipelineKind      `json:"kind"`
	Description     string            `json:"description"`
	InputSchema     *InputSchema      `json:"inputSchema,omitempty"`
	Outputs         []Output          `json:"outputs,omitempty"`
	Revision        string            `json:"revision"`
	UpdatedAt       time.Time         `json:"updatedAt"`
	OnlineResources int               `json:"onlineResources"`
	UploadResources int               `json:"uploadResources"`
	Resources       []CatalogResource `json:"resources"`
}

type CatalogResource struct {
	ClientID string `json:"clientId"`
	Name     string `json:"name"`
	Status   string `json:"status"`
}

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

type ClientResource = shared.ClientResource

type ClientHeartbeat struct {
	Proof     string            `json:"proof,omitempty"`
	Hello     string            `json:"hello,omitempty"`
	Sync      *bundle.Inventory `json:"sync,omitempty"`
	Software  *release.Status   `json:"software,omitempty"`
	ClientID  string            `json:"clientId"`
	HostID    string            `json:"hostId"`
	WorkerURL string            `json:"workerUrl"`
	System    *SystemMetrics    `json:"system"`
	GPUs      []GPUMetrics      `json:"gpus"`
	Resources []ClientResource  `json:"-"` // Projected locally from the assignment.
}

// ClientMonitor is the latest heartbeat snapshot kept in memory. It is keyed
// by clientId because several clients may share one hostId.
type ClientMonitor struct {
	Sync       *bundle.Inventory `json:"-"`
	Software   *release.Status   `json:"software,omitempty"`
	ClientID   string            `json:"clientId"`
	HostID     string            `json:"hostId"`
	WorkerURL  string            `json:"workerUrl"`
	PeerIP     string            `json:"peerIp"`
	ReceivedAt time.Time         `json:"receivedAt"`
	Stale      bool              `json:"stale"`
	System     *SystemMetrics    `json:"system"`
	GPUs       []GPUMetrics      `json:"gpus"`
	Resources  []ClientResource  `json:"resources"`
}

// ClientResourceStatus combines a Server-assigned resource with the state the
// server currently knows about it.
type ClientResourceStatus struct {
	Capability      Capability `json:"capability"`
	Capacity        int        `json:"capacity"`
	InUse           int        `json:"inUse"`
	ID              string     `json:"id"`
	Name            string     `json:"name"`
	Provider        Provider   `json:"provider"`
	Pipelines       []string   `json:"pipelines"`
	Enabled         bool       `json:"enabled"`
	Health          Health     `json:"health"`
	Blocked         bool       `json:"blocked"`
	StatusMessage   string     `json:"statusMessage"`
	Busy            bool       `json:"busy"`
	RunningPipeline string     `json:"runningPipeline"`
}

// ClientView is the API view of one mahoujin-client: liveness, declared
// resources, pipeline coverage and the GPU usage it reports.
type ClientView struct {
	Sync          *bundle.Inventory      `json:"sync,omitempty"`
	Deployment    *bundle.Deployment     `json:"deployment,omitempty"`
	LatestVersion string                 `json:"latestVersion,omitempty"`
	Software      *release.Status        `json:"software,omitempty"`
	ClientID      string                 `json:"clientId"`
	HostID        string                 `json:"hostId"`
	WorkerURL     string                 `json:"workerUrl"`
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

// RequiresUpload follows the same value semantics as input file capture.
// Object keys and ordinary strings containing "file:" are not file references.
func RequiresUpload(input any) bool {
	switch v := input.(type) {
	case string:
		return strings.HasPrefix(v, "file:") || strings.HasPrefix(v, "data:")
	case map[string]any:
		for _, child := range v {
			if RequiresUpload(child) {
				return true
			}
		}
	case []any:
		for _, child := range v {
			if RequiresUpload(child) {
				return true
			}
		}
	}
	return false
}

const HeartbeatTimeout = 15 * time.Second

func Supports(n Node, p Provider, name string, kind PipelineKind, upload bool) bool {
	if !n.Enabled || n.Provider != p || !slices.Contains(n.Pipelines, name) {
		return false
	}
	return n.Binding == "" || (n.LastHeartbeatAt != nil && time.Since(*n.LastHeartbeatAt) <= HeartbeatTimeout &&
		slices.Contains(n.Capability.Kinds, kind) && (!upload || n.Capability.FileUpload))
}

// JobProgress is a live snapshot, never a persisted job status. Value/Max
// describe the current workflow node only; Max == 0 means unknown.
type JobProgress struct {
	Stage     string    `json:"stage"`
	Node      string    `json:"node,omitempty"`
	NodeType  string    `json:"nodeType,omitempty"`
	Value     float64   `json:"value"`
	Max       float64   `json:"max"`
	UpdatedAt time.Time `json:"updatedAt"`
}

type Job struct {
	OwnerID          string          `json:"ownerId,omitempty"`
	OwnerUsername    string          `json:"ownerUsername,omitempty"`
	NeedsUpload      bool            `json:"-"`
	PipelineRevision string          `json:"pipelineRevision"`
	RequestHash      string          `json:"-"`
	SlotHeld         bool            `json:"slotHeld,omitempty"`
	ID               string          `json:"id"`
	IdempotencyKey   string          `json:"idempotencyKey"`
	Pipeline         string          `json:"pipeline"`
	Kind             PipelineKind    `json:"kind"`
	Provider         Provider        `json:"provider"`
	Input            json.RawMessage `json:"input"`
	Status           JobStatus       `json:"status"`
	Progress         *JobProgress    `json:"progress,omitempty"`
	Attempt          int             `json:"attempt"`
	MaxAttempts      int             `json:"maxAttempts"`
	NodeID           string          `json:"nodeId"`
	HostID           string          `json:"hostId"`
	RemoteJobID      string          `json:"remoteJobId"`
	Error            string          `json:"error"`
	CreatedAt        time.Time       `json:"createdAt"`
	UpdatedAt        time.Time       `json:"updatedAt"`
	StartedAt        *time.Time      `json:"startedAt"`
	FinishedAt       *time.Time      `json:"finishedAt"`
	Artifacts        []Artifact      `json:"artifacts"`
}

type JobInput struct {
	PipelineRevision string          `json:"pipelineRevision,omitempty"`
	Pipeline         string          `json:"pipeline"`
	Input            json.RawMessage `json:"input"`
	MaxAttempts      int             `json:"maxAttempts"`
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
