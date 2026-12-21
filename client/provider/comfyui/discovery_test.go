package comfyui

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"mahoujin/contracts/model"
)

func TestDiscoverModelsAndWorkflows(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/object_info":
			writer.Write([]byte(`{
				"CheckpointLoaderSimple":{"input":{"required":{"ckpt_name":[["z-model.safetensors","a-model.ckpt"]]}}},
				"LoraLoader":{"input":{"required":{"lora_name":[["style.safetensors"]]}}},
				"KSampler":{"input":{"required":{"sampler_name":[["euler","dpmpp_2m"]]}}},
				"UpscaleModelLoader":{"input":{"required":{"model_name":[["4x.pt"]]}}}
			}`))
		case "/system_stats":
			writer.Write([]byte(`{"system":{"os":"linux","ram_total":100,"ram_free":40,"comfyui_version":"test"},"devices":[{"name":"GPU 0","type":"cuda","vram_total":100,"vram_free":25,"torch_vram_total":60,"torch_vram_free":25}]}`))
		case "/api/userdata":
			writer.Write([]byte(`["ui.json","text2img.json","nested/image.json"]`))
		case "/api/userdata/workflows/text2img.json":
			writer.Write([]byte(`{"1":{"class_type":"CheckpointLoaderSimple","inputs":{"ckpt_name":"a-model.ckpt","seed":9007199254740993}}}`))
		case "/api/userdata/workflows/nested/image.json":
			writer.Write([]byte(`{"prompt":{"1":{"class_type":"Test","inputs":{"text":"hello"}}}}`))
		case "/api/userdata/workflows/ui.json":
			writer.Write([]byte(`{"nodes":[],"links":[]}`))
		default:
			http.NotFound(writer, request)
		}
	}))
	defer server.Close()
	client := &Client{HTTPClient: server.Client()}
	discovery, err := client.Discover(context.Background(), model.Node{BaseURL: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	if !discovery.WorkflowsComplete || len(discovery.Warnings) != 0 {
		t.Fatalf("warnings = %#v", discovery.Warnings)
	}
	if discovery.System == nil || len(discovery.System.Devices) != 1 || discovery.System.Devices[0].VRAMTotal != 100 || discovery.System.Devices[0].GPUUtilization != nil {
		t.Fatalf("system stats = %#v", discovery.System)
	}
	models := make(map[string]model.DiscoveredModel)
	for _, discovered := range discovery.Models {
		models[discovered.Kind] = discovered
	}
	if got := strings.Join(models["checkpoints"].Names, ","); got != "a-model.ckpt,z-model.safetensors" {
		t.Fatalf("checkpoints = %q", got)
	}
	if _, ok := models["sampler"]; ok {
		t.Fatal("sampler options must not be reported as models")
	}
	if got := strings.Join(models["upscale_models"].Names, ","); got != "4x.pt" {
		t.Fatalf("upscale models = %q", got)
	}
	if len(discovery.Workflows) != 3 {
		t.Fatalf("workflows = %#v", discovery.Workflows)
	}
	var executable int
	for _, workflow := range discovery.Workflows {
		if workflow.Executable {
			executable++
			if !strings.Contains(string(workflow.Config), "9007199254740993") && workflow.Path == "text2img.json" {
				t.Fatalf("large integer lost precision: %s", workflow.Config)
			}
		}
		if workflow.Path == "ui.json" && (workflow.Executable || workflow.Format != "ui") {
			t.Fatalf("UI workflow incorrectly marked executable: %#v", workflow)
		}
	}
	if executable != 2 {
		t.Fatalf("executable workflows = %d, want 2", executable)
	}
}

func TestDiscoverKeepsModelsWhenWorkflowsUnavailable(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/object_info" {
			writer.Write([]byte(`{"CheckpointLoaderSimple":{"input":{"required":{"ckpt_name":[["model.safetensors"]]}}}}`))
			return
		}
		if request.URL.Path == "/system_stats" {
			writer.Write([]byte(`{"system":{},"devices":[]}`))
			return
		}
		http.NotFound(writer, request)
	}))
	defer server.Close()
	client := &Client{HTTPClient: server.Client()}
	discovery, err := client.Discover(context.Background(), model.Node{BaseURL: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	if discovery.WorkflowsComplete || len(discovery.Models) != 1 || len(discovery.Warnings) != 1 {
		t.Fatalf("discovery = %#v", discovery)
	}
}

func TestWorkflowListFormatsAndPathSafety(t *testing.T) {
	value, err := decodeJSON([]byte(`{"workflows":[{"path":"nested/a.json"},{"name":"b.json"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	set := make(map[string]struct{})
	collectWorkflowPaths(value, set)
	if len(set) != 2 {
		t.Fatalf("paths = %#v", set)
	}
	value, err = decodeJSON([]byte(`[["nested/a.json","nested","a.json"],["b.json","b.json"]]`))
	if err != nil {
		t.Fatal(err)
	}
	set = make(map[string]struct{})
	collectWorkflowPaths(value, set)
	if len(set) != 2 {
		t.Fatalf("split paths = %#v", set)
	}
	if _, exists := set["a.json"]; exists {
		t.Fatalf("split basename incorrectly became a root workflow: %#v", set)
	}
	for _, invalid := range []string{"../secret.json", "/absolute.json", "workflow.txt", "workflows/../../secret.json"} {
		if _, ok := normalizeWorkflowPath(invalid); ok {
			t.Fatalf("accepted unsafe workflow path %q", invalid)
		}
	}
	if got, ok := normalizeWorkflowPath("workflows/nested/a.json"); !ok || got != "nested/a.json" {
		t.Fatalf("normalizeWorkflowPath() = %q, %t", got, ok)
	}
	if got := escapeWorkflowPath("nested/a.json"); got != "workflows%2Fnested%2Fa.json" {
		t.Fatalf("escapeWorkflowPath() = %q", got)
	}
}
