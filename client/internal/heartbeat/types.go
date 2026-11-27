package heartbeat

type GPUMetrics struct {
	Index       int      `json:"index"`
	Name        string   `json:"name"`
	Utilization *float64 `json:"utilization"`
	MemoryTotal int64    `json:"memoryTotal"`
	MemoryUsed  int64    `json:"memoryUsed"`
	MemoryFree  int64    `json:"memoryFree"`
	Temperature *float64 `json:"temperature"`
}

type Payload struct {
	ClientID string       `json:"clientId"`
	HostID   string       `json:"hostId"`
	GPUs     []GPUMetrics `json:"gpus"`
}
