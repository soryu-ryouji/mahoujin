package metrics

import (
	"math"
	"sync"

	"mahoujin/client/internal/heartbeat"
)

// systemSample is one raw read of the host counters. CPUTotal and CPUIdle are
// cumulative values; the utilization is the delta between two samples.
type systemSample struct {
	CPUTotal        uint64
	CPUIdle         uint64
	MemoryTotal     int64
	MemoryAvailable int64
}

// systemSampler remembers the previous counter snapshot so CPU utilization can
// be derived. It is safe for concurrent use.
type systemSampler struct {
	mu          sync.Mutex
	previous    systemSample
	initialized bool
}

func (s *systemSampler) collect(sample func() (systemSample, error)) (heartbeat.SystemMetrics, error) {
	current, err := sample()
	if err != nil {
		return heartbeat.SystemMetrics{}, err
	}
	result := heartbeat.SystemMetrics{MemoryTotal: current.MemoryTotal}
	available := current.MemoryAvailable
	if available < 0 {
		available = 0
	}
	if available > current.MemoryTotal {
		available = current.MemoryTotal
	}
	if current.MemoryTotal > 0 {
		result.MemoryUsed = current.MemoryTotal - available
	}

	s.mu.Lock()
	// idle 变小说明计数器被重置，本轮跳过 CPU 而不是算出一个 100% 的假值。
	if s.initialized && current.CPUTotal > s.previous.CPUTotal && current.CPUIdle >= s.previous.CPUIdle {
		totalDelta := current.CPUTotal - s.previous.CPUTotal
		idleDelta := current.CPUIdle - s.previous.CPUIdle
		if idleDelta > totalDelta {
			idleDelta = totalDelta
		}
		utilization := float64(totalDelta-idleDelta) / float64(totalDelta) * 100
		utilization = math.Round(math.Min(100, math.Max(0, utilization))*10) / 10
		result.CPUUtilization = &utilization
	}
	s.previous = current
	s.initialized = true
	s.mu.Unlock()
	return result, nil
}

var defaultSystemSampler systemSampler

// CollectSystem reports host CPU utilization and memory usage. CPUUtilization
// stays nil on the first call because there is no earlier sample to compare.
func CollectSystem() (heartbeat.SystemMetrics, error) {
	return defaultSystemSampler.collect(sampleSystem)
}
