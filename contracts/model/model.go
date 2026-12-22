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

// Node is a generation resource assigned by the Server. BaseURL points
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
	// Pipelines contains only assignments verified by the Server.
	Pipelines            []string   `json:"pipelines"`
	PublicationConflicts []string   `json:"publicationConflicts,omitempty"`
	Enabled              bool       `json:"enabled"`
	Blocked              bool       `json:"blocked"`
	Health               Health     `json:"health"`
	StatusMessage        string     `json:"statusMessage"`
	LastCheckedAt        *time.Time `json:"lastCheckedAt"`
	LastAssignedAt       *time.Time `json:"lastAssignedAt"`
	LastHeartbeatAt      *time.Time `json:"lastHeartbeatAt"`
	CreatedAt            time.Time  `json:"createdAt"`
	UpdatedAt            time.Time  `json:"updatedAt"`
}

type Pipeline struct {
	Revision    string          `json:"revision"`
	Name        string          `json:"name"`
	Alias       string          `json:"alias,omitempty"`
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
	Alias       string          `json:"alias,omitempty"`
	Kind        PipelineKind    `json:"kind"`
	Provider    Provider        `json:"provider"`
	Description string          `json:"description"`
	Config      json.RawMessage `json:"config"`
	InputSchema *InputSchema    `json:"inputSchema,omitempty"`
	Outputs     []Output        `json:"outputs,omitempty"`
}

// Capability is the public, credential-free provider catalog entry.
type Capability struct {
	ID         Provider        `json:"id"`
	Label      string          `json:"label"`
	Kinds      []PipelineKind  `json:"kinds"`
	Target     string          `json:"target"`
	FileUpload bool            `json:"fileUpload"`
	Example    json.RawMessage `json:"example,omitempty"`
}

// ClientResource is projected from the Server catalog for monitoring and scheduling.
type ClientResource struct {
	Publications []Publication `json:"publications,omitempty"`
	Capability   Capability    `json:"capability"`
	Capacity     int           `json:"capacity"`
	Binding      string        `json:"binding"`
	ID           string        `json:"id"`
	Name         string        `json:"name"`
	Provider     Provider      `json:"provider"`
	Pipelines    []string      `json:"-"`
	Conflicts    []string      `json:"-"`
	Enabled      bool          `json:"enabled"`
}
