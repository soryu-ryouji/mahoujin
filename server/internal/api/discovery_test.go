package api

import (
	"encoding/json"
	"log/slog"
	"mahoujin/client/worker"
	"net/http"
	"net/http/httptest"

	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"mahoujin/client/provider/comfyui"
	"mahoujin/server/internal/model"
	"mahoujin/server/internal/provider"
	"mahoujin/server/internal/scheduler"
	"mahoujin/server/internal/store"
)

type discoveryResponse struct {
	Node      model.Node                 `json:"node"`
	Models    []model.DiscoveredModel    `json:"models"`
	Workflows []model.DiscoveredWorkflow `json:"workflows"`
	Warnings  []string                   `json:"warnings"`
	Imported  int                        `json:"imported"`
	Updated   int                        `json:"updated"`
	Existing  int                        `json:"existing"`
}

func TestDiscoverNodeImportsAndSynchronizesWorkflow(t *testing.T) {
	workflowBody := `{"1":{"class_type":"CheckpointLoaderSimple","inputs":{"ckpt_name":"model.safetensors","seed":1}}}`
	comfy := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/object_info":
			writer.Write([]byte(`{"CheckpointLoaderSimple":{"input":{"required":{"ckpt_name":[["model.safetensors"]]}}}}`))
		case "/system_stats":
			writer.Write([]byte(`{"system":{"os":"linux"},"devices":[]}`))
		case "/api/userdata":
			writer.Write([]byte(`["text2img.json","ui.json"]`))
		case "/api/userdata/workflows/text2img.json":
			writer.Write([]byte(workflowBody))
		case "/api/userdata/workflows/ui.json":
			writer.Write([]byte(`{"nodes":[],"links":[]}`))
		default:
			http.NotFound(writer, request)
		}
	}))
	defer comfy.Close()
	storage, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer storage.Close()
	providers := provider.NewRegistry(comfyui.Definition(&comfyui.Client{HTTPClient: comfy.Client()}))
	application := New(storage, scheduler.New(storage, providers, t.TempDir(), nil), "secret", "", slog.New(slog.DiscardHandler))
	now := time.Now()
	node := model.Node{ID: store.NodeID("client-a", "comfyui"), Name: "PC A", Provider: model.ProviderComfyUI,
		BaseURL: comfy.URL, HostID: "pc-a", ClientID: "client-a", ResourceID: "comfyui",
		WorkerURL: comfy.URL, Pipelines: []string{}, AutoPipelines: true, Enabled: true, Health: model.HealthUnknown,
		CreatedAt: now, UpdatedAt: now}
	if err := storage.CreateNode(t.Context(), node); err != nil {
		t.Fatal(err)
	}

	assertStatus(t, performRequest(application, http.MethodPost, "/api/v1/nodes/"+node.ID+"/discover", "", ""), http.StatusUnauthorized)
	discover := func() discoveryResponse {
		response := performRequest(application, http.MethodPost, "/api/v1/nodes/"+node.ID+"/discover", "", "secret")
		assertStatus(t, response, http.StatusOK)
		var result discoveryResponse
		if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	result := discover()
	if result.Imported != 1 || result.Updated != 0 || result.Existing != 0 {
		t.Fatalf("first discovery counts = %#v", result)
	}
	if len(result.Models) != 1 || len(result.Workflows) != 2 || len(result.Node.Pipelines) != 1 {
		t.Fatalf("first discovery = %#v", result)
	}
	if result.Workflows[0].Pipeline != "comfyui-text2img" {
		t.Fatalf("imported pipeline = %#v", result)
	}
	if !result.Node.AutoPipelines || len(result.Node.DiscoveredPipelines) != 1 || result.Node.Pipelines[0] != "comfyui-text2img" {
		t.Fatalf("auto pipelines were not associated: %#v", result.Node)
	}
	if len(result.Warnings) != 0 {
		t.Fatalf("auto discovery should not ask for manual pipelines: %#v", result.Warnings)
	}
	if result.Workflows[1].Executable || result.Workflows[1].ImportStatus != "unsupported" {
		t.Fatalf("UI workflow = %#v", result.Workflows[1])
	}

	result = discover()
	if result.Imported != 0 || result.Updated != 0 || result.Existing != 1 {
		t.Fatalf("second discovery counts = %#v", result)
	}
	workflowBody = strings.Replace(workflowBody, `"seed":1`, `"seed":2`, 1)
	result = discover()
	if result.Imported != 0 || result.Updated != 1 || result.Existing != 0 {
		t.Fatalf("third discovery counts = %#v", result)
	}
	pipeline, err := storage.GetPipeline(t.Context(), "comfyui-text2img")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(pipeline.Config), `"seed":2`) || pipeline.Description == "" {
		t.Fatalf("synchronized pipeline = %s", pipeline.Config)
	}
	pipelines, err := storage.ListPipelines(t.Context(), time.Now().Add(-monitorStaleAfter))
	if err != nil || len(pipelines) != 1 {
		t.Fatalf("pipelines = %#v, err = %v", pipelines, err)
	}

	// An authoritative empty list retires the last published name.
	if _, err := storage.SyncDiscoveredPipelines(t.Context(), node, &model.NodeDiscovery{WorkflowsComplete: true}); err != nil {
		t.Fatal(err)
	}
	if remaining, err := storage.ListPipelines(t.Context(), time.Now().Add(-monitorStaleAfter)); err != nil || len(remaining) != 0 {
		t.Fatal(remaining, err)
	}
}

func TestAutoDiscoveryAssociatesPipelinesWithResource(t *testing.T) {
	comfy := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/object_info":
			writer.Write([]byte(`{"CheckpointLoaderSimple":{"input":{"required":{"ckpt_name":[["model.safetensors"]]}}}}`))
		case "/system_stats":
			writer.Write([]byte(`{"system":{"os":"linux"},"devices":[]}`))
		case "/api/userdata":
			writer.Write([]byte(`["auto-image.json"]`))
		case "/api/userdata/workflows/auto-image.json":
			writer.Write([]byte(`{"1":{"class_type":"CheckpointLoaderSimple","inputs":{"ckpt_name":"model.safetensors"}}}`))
		default:
			http.NotFound(writer, request)
		}
	}))
	defer comfy.Close()
	storage, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer storage.Close()
	application := New(storage, scheduler.New(storage, provider.NewRegistry(comfyui.Definition(&comfyui.Client{HTTPClient: comfy.Client()})), t.TempDir(), slog.New(slog.DiscardHandler)), "secret", "", slog.New(slog.DiscardHandler))
	now := time.Now()
	node := model.Node{
		ID: store.NodeID("client-a", "comfyui"), Name: "PC A", Provider: model.ProviderComfyUI,
		BaseURL: comfy.URL, HostID: "pc-a", ClientID: "client-a", ResourceID: "comfyui",
		WorkerURL: comfy.URL, Enabled: true, AutoPipelines: true, Health: model.HealthUnknown,
		CreatedAt: now, UpdatedAt: now,
	}
	if err := storage.CreateNode(t.Context(), node); err != nil {
		t.Fatal(err)
	}
	application.autoDiscoverNode(node)

	updated, err := storage.GetNode(t.Context(), node.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(updated.Pipelines, "comfyui-auto-image") || !slices.Contains(updated.DiscoveredPipelines, "comfyui-auto-image") {
		t.Fatalf("auto discovery did not associate the pipeline: %#v", updated)
	}
	if updated.LastDiscoveryAttemptAt == nil || updated.LastDiscoveredAt == nil || updated.DiscoveryError != "" {
		t.Fatalf("discovery status = %#v", updated)
	}
	if err := storage.UpdateNodeHealth(t.Context(), node.ID, node.Provider, node.BaseURL, node.Binding, model.HealthOnline, "ok", now); err != nil {
		t.Fatal(err)
	}
	updated, err = storage.GetNode(t.Context(), node.ID)
	if err != nil {
		t.Fatal(err)
	}
	job := model.Job{ID: "job-auto", IdempotencyKey: "job-auto", Pipeline: "comfyui-auto-image",
		Kind: model.PipelineKindImage, Provider: model.ProviderComfyUI, Input: []byte(`{}`),
		Status: model.JobQueued, MaxAttempts: 1, CreatedAt: now, UpdatedAt: now}
	if _, _, err := storage.CreateJob(t.Context(), job); err != nil {
		t.Fatal(err)
	}
	if claimed, err := storage.ClaimJob(t.Context(), job.ID, updated, "comfyui-auto-image", now); err != nil || !claimed {
		t.Fatalf("discovered pipeline claim = %v, %v", claimed, err)
	}
}

func TestHeartbeatTriggersAutoDiscoveryThroughAgent(t *testing.T) {
	comfy := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/object_info":
			writer.Write([]byte(`{"CheckpointLoaderSimple":{"input":{"required":{"ckpt_name":[["model.safetensors"]]}}}}`))
		case "/system_stats":
			writer.Write([]byte(`{"system":{"os":"linux"},"devices":[]}`))
		case "/api/userdata":
			writer.Write([]byte(`["auto-image.json"]`))
		case "/api/userdata/workflows/auto-image.json":
			writer.Write([]byte(`{"1":{"class_type":"CheckpointLoaderSimple","inputs":{"ckpt_name":"model.safetensors"}}}`))
		default:
			http.NotFound(writer, request)
		}
	}))
	defer comfy.Close()
	heartbeat := startWorker(t, worker.Resource{ID: "comfyui", Provider: "comfyui", BaseURL: comfy.URL, AutoPipelines: true, Enabled: true})
	storage, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer storage.Close()
	application := New(storage, scheduler.New(storage, provider.NewRemoteRegistry("client-secret", storage), t.TempDir(), nil), "secret", "", nil)
	application.SetClientToken("client-secret")
	assertStatus(t, performRequest(application, http.MethodPost, "/api/v1/client/heartbeat", heartbeat, "client-secret"), http.StatusOK)

	nodeID := store.NodeID("client-a", "comfyui")
	deadline := time.Now().Add(3 * time.Second)
	for {
		node, err := storage.GetNode(t.Context(), nodeID)
		if err != nil {
			t.Fatal(err)
		}
		if node.LastDiscoveredAt != nil {
			if !node.AutoPipelines || !slices.Contains(node.Pipelines, "comfyui-auto-image") {
				t.Fatalf("auto discovery result = %#v", node)
			}
			if node.DiscoveryError != "" {
				t.Fatalf("auto discovery error = %q", node.DiscoveryError)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("auto discovery did not finish: %#v", node)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
