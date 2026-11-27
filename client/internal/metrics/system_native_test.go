//go:build windows || linux

package metrics

import "testing"

func TestSampleSystemReadsHostCounters(t *testing.T) {
	sample, err := sampleSystem()
	if err != nil {
		t.Fatal(err)
	}
	if sample.MemoryTotal <= 0 {
		t.Fatalf("memory total = %d", sample.MemoryTotal)
	}
	if sample.MemoryAvailable < 0 || sample.MemoryAvailable > sample.MemoryTotal {
		t.Fatalf("memory available = %d, total = %d", sample.MemoryAvailable, sample.MemoryTotal)
	}
	if sample.CPUTotal == 0 || sample.CPUIdle > sample.CPUTotal {
		t.Fatalf("cpu total = %d, idle = %d", sample.CPUTotal, sample.CPUIdle)
	}
}
