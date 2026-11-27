package config

import "testing"

func TestNormalizeResourcesAutoPipelinesDefaults(t *testing.T) {
	empty := []string{}
	manual := []string{"yue2-ballad"}
	tests := []struct {
		name          string
		provider      string
		pipelines     *[]string
		autoPipelines *bool
		wantAuto      bool
		wantPipelines int
	}{
		{name: "yue2 omitted pipelines", provider: "yue2", wantAuto: true},
		{name: "yue2 explicit empty pipelines", provider: "yue2", pipelines: &empty, wantAuto: true},
		{name: "yue2 explicit empty pipelines with auto off", provider: "yue2", pipelines: &empty, autoPipelines: boolPointer(false), wantAuto: false},
		{name: "yue2 manual pipeline", provider: "yue2", pipelines: &manual, wantAuto: false, wantPipelines: 1},
		{name: "yue2 explicit auto with manual pipeline", provider: "yue2", pipelines: &manual, autoPipelines: boolPointer(true), wantAuto: true, wantPipelines: 1},
		{name: "comfyui omitted pipelines", provider: "comfyui", wantAuto: true},
		{name: "comfyui explicit empty pipelines", provider: "comfyui", pipelines: &empty, wantAuto: false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			file := File{Resources: []Resource{{
				ID: "resource-1", Provider: test.provider, BaseURL: "http://127.0.0.1:18087",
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

func boolPointer(value bool) *bool {
	return &value
}
