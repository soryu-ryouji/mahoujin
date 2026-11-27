package model

import (
	"encoding/json"
	"time"
)

type Provider string

const (
	ProviderComfyUI Provider = "comfyui"
	ProviderYuE2    Provider = "yue2"
)

type PipelineKind string

const (
	PipelineKindImage PipelineKind = "image"
	PipelineKindAudio PipelineKind = "audio"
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

type Node struct {
	ID             string     `json:"id"`
	Name           string     `json:"name"`
	Provider       Provider   `json:"provider"`
	BaseURL        string     `json:"baseUrl"`
	HostID         string     `json:"hostId"`
	Pipelines      []string   `json:"pipelines"`
	Enabled        bool       `json:"enabled"`
	Blocked        bool       `json:"blocked"`
	Health         Health     `json:"health"`
	StatusMessage  string     `json:"statusMessage"`
	LastCheckedAt  *time.Time `json:"lastCheckedAt"`
	LastAssignedAt *time.Time `json:"lastAssignedAt"`
	CreatedAt      time.Time  `json:"createdAt"`
	UpdatedAt      time.Time  `json:"updatedAt"`
}

type NodeInput struct {
	Name      string   `json:"name"`
	Provider  Provider `json:"provider"`
	BaseURL   string   `json:"baseUrl"`
	HostID    string   `json:"hostId"`
	Pipelines []string `json:"pipelines"`
	Enabled   bool     `json:"enabled"`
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

type Summary struct {
	Nodes NodeSummary `json:"nodes"`
	Jobs  JobSummary  `json:"jobs"`
	Hosts HostSummary `json:"hosts"`
}
