package heartbeat

import "mahoujin/client/internal/resource"

type GPUMetrics struct {
	Index       int      `json:"index"`
	Name        string   `json:"name"`
	Utilization *float64 `json:"utilization"`
	MemoryTotal int64    `json:"memoryTotal"`
	MemoryUsed  int64    `json:"memoryUsed"`
	MemoryFree  int64    `json:"memoryFree"`
	Temperature *float64 `json:"temperature"`
}

// SystemMetrics describes the host itself. CPUUtilization is null until the
// collector has two samples to compare.
type SystemMetrics struct {
	CPUUtilization *float64 `json:"cpuUtilization"`
	MemoryTotal    int64    `json:"memoryTotal"`
	MemoryUsed     int64    `json:"memoryUsed"`
}

type Payload struct {
	ClientID  string              `json:"clientId"`
	HostID    string              `json:"hostId"`
	AgentURL  string              `json:"agentUrl,omitempty"`
	System    *SystemMetrics      `json:"system,omitempty"`
	GPUs      []GPUMetrics        `json:"gpus"`
	Resources []resource.Resource `json:"resources,omitempty"`
}
