package metrics

import "testing"

func TestParseNvidiaSMI(t *testing.T) {
	metrics, err := ParseNvidiaSMI("0, \"NVIDIA GeForce RTX 4060, Test\", 37, 8192, 2048, 6144, 61\n1, NVIDIA H100, N/A, 81920, 0, 81920, N/A\n")
	if err != nil {
		t.Fatal(err)
	}
	if len(metrics) != 2 {
		t.Fatalf("metrics = %#v", metrics)
	}
	if metrics[0].Index != 0 || metrics[0].Utilization == nil || *metrics[0].Utilization != 37 || metrics[0].MemoryUsed != 2048*1024*1024 || metrics[0].Temperature == nil || *metrics[0].Temperature != 61 {
		t.Fatalf("first GPU = %#v", metrics[0])
	}
	if metrics[1].Utilization != nil || metrics[1].Temperature != nil || metrics[1].MemoryTotal != 81920*1024*1024 {
		t.Fatalf("second GPU = %#v", metrics[1])
	}
}

func TestParseNvidiaSMIRejectsInvalidOutput(t *testing.T) {
	if _, err := ParseNvidiaSMI(""); err == nil {
		t.Fatal("expected empty output error")
	}
	if _, err := ParseNvidiaSMI("0, GPU, bad, 8192, 0, 8192, 50"); err == nil {
		t.Fatal("expected invalid utilization error")
	}
}
