package metrics

import "testing"

func TestSystemSamplerDerivesCPUUtilization(t *testing.T) {
	sampler := &systemSampler{}
	samples := []systemSample{
		{CPUTotal: 1000, CPUIdle: 800, MemoryTotal: 16 << 30, MemoryAvailable: 8 << 30},
		{CPUTotal: 2000, CPUIdle: 1600, MemoryTotal: 16 << 30, MemoryAvailable: 12 << 30},
	}
	index := 0
	sample := func() (systemSample, error) {
		value := samples[index]
		index++
		return value, nil
	}

	first, err := sampler.collect(sample)
	if err != nil {
		t.Fatal(err)
	}
	if first.CPUUtilization != nil {
		t.Fatalf("first sample must not report CPU utilization: %#v", first)
	}
	if first.MemoryTotal != 16<<30 || first.MemoryUsed != 8<<30 {
		t.Fatalf("first memory = %#v", first)
	}

	second, err := sampler.collect(sample)
	if err != nil {
		t.Fatal(err)
	}
	if second.CPUUtilization == nil || *second.CPUUtilization != 20 {
		t.Fatalf("CPU utilization = %v, want 20", second.CPUUtilization)
	}
	if second.MemoryUsed != 4<<30 {
		t.Fatalf("memory used = %d", second.MemoryUsed)
	}
}

func TestSystemSamplerClampsUnsortedCounters(t *testing.T) {
	sampler := &systemSampler{previous: systemSample{CPUTotal: 500, CPUIdle: 400}, initialized: true}
	sample := func() (systemSample, error) {
		// 内核计数回绕或容器迁移时 idle 可能变小，不能算出负数或超过 100%。
		return systemSample{CPUTotal: 600, CPUIdle: 100, MemoryTotal: 8 << 30, MemoryAvailable: 12 << 30}, nil
	}
	result, err := sampler.collect(sample)
	if err != nil {
		t.Fatal(err)
	}
	if result.CPUUtilization != nil {
		t.Fatalf("CPU utilization = %v, want nil after counter reset", *result.CPUUtilization)
	}
	if result.MemoryUsed != 0 {
		t.Fatalf("memory used = %d, want 0 when available exceeds total", result.MemoryUsed)
	}
}
