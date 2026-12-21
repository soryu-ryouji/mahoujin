package config

import "testing"

func TestNormalizeResourcesAutoPipelinesDefaults(t *testing.T) {
	empty := []string{}
	manual := []string{"manual-sfx"}
	tests := []struct {
		name          string
		provider      string
		pipelines     *[]string
		autoPipelines *bool
		wantAuto      bool
		wantPipelines int
	}{
		{name: "explicit auto off", provider: "comfyui", autoPipelines: boolPointer(false)},
		{name: "manual pipeline", provider: "comfyui", pipelines: &manual, wantPipelines: 1},
		{name: "explicit auto with manual pipeline", provider: "comfyui", pipelines: &manual, autoPipelines: boolPointer(true), wantAuto: true, wantPipelines: 1},
		{name: "comfyui omitted pipelines", provider: "comfyui", wantAuto: true},
		{name: "comfyui explicit empty pipelines", provider: "comfyui", pipelines: &empty, wantAuto: false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			file := File{Resources: []Resource{{
				ID: "resource-1", Provider: test.provider, BaseURL: "http://127.0.0.1:8188",
				Pipelines: test.pipelines, AutoPipelines: test.autoPipelines,
			}}}
			resources, err := file.NormalizeResources()
			if err != nil {
				t.Fatal(err)
			}
			if len(resources) != 1 {
				t.Fatalf("resources = %#v", resources)
			}
			if resources[0].AutoPipelines != test.wantAuto {
				t.Fatalf("AutoPipelines = %v, want %v", resources[0].AutoPipelines, test.wantAuto)
			}
			if len(resources[0].Pipelines) != test.wantPipelines {
				t.Fatalf("Pipelines = %#v, want %d entries", resources[0].Pipelines, test.wantPipelines)
			}
		})
	}
}

func TestRejectMalformedProvider(t *testing.T) {
	file := File{Resources: []Resource{{ID: "old", Provider: "bad provider", BaseURL: "http://localhost:8188"}}}
	if _, err := file.NormalizeResources(); err == nil {
		t.Fatal("unsupported provider should not be proxied")
	}
}

func boolPointer(value bool) *bool {
	return &value
}
