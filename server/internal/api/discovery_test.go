package api

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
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
		AgentURL: comfy.URL, Pipelines: []string{}, Enabled: true, Health: model.HealthUnknown, CreatedAt: now, UpdatedAt: now}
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
	if len(result.Models) != 1 || len(result.Workflows) != 2 || len(result.Node.Pipelines) != 0 {
		t.Fatalf("first discovery = %#v", result)
	}
	if result.Workflows[0].Pipeline != "comfyui-text2img" {
		t.Fatalf("imported pipeline = %#v", result)
	}
	if !strings.Contains(strings.Join(result.Warnings, "\n"), "client 配置") {
		t.Fatalf("discovery does not explain that pipelines must be declared by the client: %#v", result.Warnings)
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
