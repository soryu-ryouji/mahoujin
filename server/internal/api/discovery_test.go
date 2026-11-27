package api

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"mahoujin/server/internal/model"
	"mahoujin/server/internal/provider"
	"mahoujin/server/internal/provider/comfyui"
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
	providers := provider.NewRegistry(&comfyui.Client{HTTPClient: comfy.Client()}, provider.YuE2{})
	application := New(storage, scheduler.New(storage, providers, t.TempDir(), nil), "secret", "", slog.New(slog.DiscardHandler))
	now := time.Now()
	node := model.Node{ID: store.NodeID("client-a", "comfyui"), Name: "PC A", Provider: model.ProviderComfyUI,
		BaseURL: comfy.URL, LocalURL: comfy.URL, HostID: "pc-a", ClientID: "client-a", ResourceID: "comfyui",
		AgentURL: comfy.URL, Pipelines: []string{}, AutoPipelines: true, Enabled: true, Health: model.HealthUnknown,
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
	if !strings.Contains(string(pipeline.Config), `"seed":2`) || !pipelineHasSource(pipeline.Config, model.PipelineSource{Provider: model.ProviderComfyUI, NodeID: node.ID, Path: "workflows/text2img.json"}) {
		t.Fatalf("synchronized pipeline = %s", pipeline.Config)
	}
	pipelines, err := storage.ListPipelines(t.Context())
	if err != nil || len(pipelines) != 1 {
		t.Fatalf("pipelines = %#v, err = %v", pipelines, err)
	}

	// Turning auto discovery off keeps the imported pipelines visible but
	// makes them non-schedulable until the client declares them manually.
	manualNode := result.Node
	manualNode.AutoPipelines = false
	manualNode.UpdatedAt = time.Now()
	if err := storage.UpdateNode(t.Context(), manualNode); err != nil {
		t.Fatal(err)
	}
	result = discover()
	if result.Node.AutoPipelines || len(result.Node.Pipelines) != 0 || len(result.Node.DiscoveredPipelines) != 1 {
		t.Fatalf("manual mode effective pipelines = %#v", result.Node)
	}
	if !strings.Contains(strings.Join(result.Warnings, "\n"), "autoPipelines") {
		t.Fatalf("manual mode warning = %#v", result.Warnings)
	}
}

func TestImportWorkflowDoesNotOverwriteManualPipeline(t *testing.T) {
	storage, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer storage.Close()
	now := time.Now()
	manual := model.Pipeline{
		Name: "comfyui-text2img", Kind: model.PipelineKindImage, Provider: model.ProviderComfyUI,
		Config: json.RawMessage(`{"workflow":{"1":{"class_type":"Manual","inputs":{}}}}`), CreatedAt: now, UpdatedAt: now,
	}
	if err := storage.CreatePipeline(t.Context(), manual); err != nil {
		t.Fatal(err)
	}
	node := model.Node{ID: "node-a", Name: "PC A", Provider: model.ProviderComfyUI, BaseURL: "http://127.0.0.1:8188", HostID: "pc-a", Pipelines: []string{}, CreatedAt: now, UpdatedAt: now}
	if err := storage.CreateNode(t.Context(), node); err != nil {
		t.Fatal(err)
	}
	source := model.PipelineSource{Provider: model.ProviderComfyUI, NodeID: node.ID, Path: "workflows/text2img.json"}
	config, err := addPipelineSource(json.RawMessage(`{"workflow":{"1":{"class_type":"Remote","inputs":{}}}}`), source)
	if err != nil {
		t.Fatal(err)
	}
	baseName := discoveredPipelineName("text2img.json")
	input := store.PipelineSyncInput{
		BaseName: baseName, AlternateName: alternateDiscoveredPipelineName(baseName, node.ID, "text2img.json"),
		Description: "imported", Config: config, Source: source,
	}
	results, err := storage.SyncDiscoveredPipelines(t.Context(), node, []store.PipelineSyncInput{input})
	if err != nil || len(results) != 1 {
		t.Fatalf("SyncDiscoveredPipelines() = %#v, %v", results, err)
	}
	if results[0].Pipeline == manual.Name || results[0].Status != "imported" {
		t.Fatalf("sync result = %#v", results[0])
	}
	unchanged, err := storage.GetPipeline(t.Context(), manual.Name)
	if err != nil {
		t.Fatal(err)
	}
	if string(unchanged.Config) != string(manual.Config) {
		t.Fatalf("manual pipeline overwritten: %s", unchanged.Config)
	}
	alternateName := results[0].Pipeline
	if err := storage.DeletePipeline(t.Context(), manual.Name); err != nil {
		t.Fatal(err)
	}
	results, err = storage.SyncDiscoveredPipelines(t.Context(), node, []store.PipelineSyncInput{input})
	if err != nil || results[0].Pipeline != alternateName || results[0].Status != "existing" {
		t.Fatalf("repeat sync after conflict removal = %#v, %v", results, err)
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
	application := New(storage, scheduler.New(storage, provider.NewRegistry(&comfyui.Client{HTTPClient: comfy.Client()}, provider.YuE2{}), t.TempDir(), slog.New(slog.DiscardHandler)), "secret", "", slog.New(slog.DiscardHandler))
	now := time.Now()
	node := model.Node{
		ID: store.NodeID("client-a", "comfyui"), Name: "PC A", Provider: model.ProviderComfyUI,
		BaseURL: comfy.URL, LocalURL: comfy.URL, HostID: "pc-a", ClientID: "client-a", ResourceID: "comfyui",
		AgentURL: comfy.URL, Enabled: true, AutoPipelines: true, Health: model.HealthUnknown,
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
	if err := storage.UpdateNodeHealth(t.Context(), node.ID, node.Provider, node.BaseURL, model.HealthOnline, "ok", now); err != nil {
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
	target, err := url.Parse(comfy.URL)
	if err != nil {
		t.Fatal(err)
	}
	agent := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Header.Get("Authorization") != "Bearer client-secret" {
			writeError(writer, http.StatusUnauthorized, "unauthorized", "missing agent token")
			return
		}
		proxy := &httputil.ReverseProxy{Rewrite: func(out *httputil.ProxyRequest) {
			suffix := strings.TrimPrefix(request.URL.Path, "/agent/v1/resources/comfyui")
			if suffix == "" {
				suffix = "/"
			}
			out.Out.URL.Scheme = target.Scheme
			out.Out.URL.Host = target.Host
			out.Out.URL.Path = suffix
			out.Out.Host = target.Host
		}}
		proxy.ServeHTTP(writer, request)
	}))
	defer agent.Close()

	storage, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer storage.Close()
	comfyClient := &comfyui.Client{HTTPClient: provider.NewAgentHTTPClient("client-secret")}
	application := New(storage, scheduler.New(storage, provider.NewRegistry(comfyClient, provider.YuE2{}), t.TempDir(), slog.New(slog.DiscardHandler)), "secret", "", slog.New(slog.DiscardHandler))
	application.SetClientToken("client-secret")
	heartbeat := `{"clientId":"client-a","hostId":"host-a","agentUrl":"` + agent.URL +
		`","gpus":[],"resources":[{"id":"comfyui","name":"ComfyUI","provider":"comfyui","baseUrl":"` + comfy.URL +
		`","pipelines":[],"autoPipelines":true,"enabled":true}]}`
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

func TestDiscoveredPipelineNames(t *testing.T) {
	if got := discoveredPipelineName("文生图.json"); got != "comfyui-workflow" {
		t.Fatalf("Chinese workflow name = %q", got)
	}
	longName := discoveredPipelineName(strings.Repeat("long-name-", 20) + ".json")
	if len(longName) > 64 || !namePattern.MatchString(longName) {
		t.Fatalf("long pipeline name = %q", longName)
	}
	alternate := alternateDiscoveredPipelineName(longName, "node-a", "text2img.json")
	if len(alternate) > 64 || alternate == longName || !namePattern.MatchString(alternate) {
		t.Fatalf("alternate pipeline name = %q", alternate)
	}
}
