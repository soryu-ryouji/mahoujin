package api

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"mahoujin/server/internal/model"
	"mahoujin/server/internal/provider"
	"mahoujin/server/internal/provider/comfyui"
	"mahoujin/server/internal/scheduler"
	"mahoujin/server/internal/store"
)

func newYuE2TestAPI(t *testing.T) (*API, *store.Store) {
	t.Helper()
	storage, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { storage.Close() })
	application := New(storage,
		scheduler.New(storage, provider.NewRegistry(comfyui.NewClient(), provider.YuE2{}), t.TempDir(), nil),
		"admin-secret", "", slog.New(slog.DiscardHandler))
	application.SetClientToken("client-secret")
	return application, storage
}

func yue2Heartbeat(resource string) string {
	return `{"clientId":"client-a","hostId":"host-a","agentUrl":"http://127.0.0.1:9100","gpus":[],"resources":[` + resource + `]}`
}

func decodeHeartbeatNodes(t *testing.T, application *API) []model.Node {
	t.Helper()
	response := performRequest(application, http.MethodPost, "/api/v1/client/heartbeat",
		yue2Heartbeat(`{"id":"yue2-main","name":"PC / YuE2","provider":"yue2","baseUrl":"http://127.0.0.1:18087","pipelines":[],"autoPipelines":true,"enabled":true}`),
		"client-secret")
	assertStatus(t, response, http.StatusOK)
	var result struct {
		Resources []model.Node `json:"resources"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	return result.Resources
}

func TestYuE2HeartbeatAutoCreatesPipeline(t *testing.T) {
	application, storage := newYuE2TestAPI(t)

	nodes := decodeHeartbeatNodes(t, application)
	if len(nodes) != 1 {
		t.Fatalf("nodes = %#v", nodes)
	}
	node := nodes[0]
	if !slices.Contains(node.Pipelines, yue2DefaultPipelineName) ||
		!slices.Contains(node.DiscoveredPipelines, yue2DefaultPipelineName) {
		t.Fatalf("node pipelines = %#v, discovered = %#v", node.Pipelines, node.DiscoveredPipelines)
	}

	pipeline, err := storage.GetPipeline(t.Context(), yue2DefaultPipelineName)
	if err != nil {
		t.Fatal(err)
	}
	if pipeline.Provider != model.ProviderYuE2 || pipeline.Kind != model.PipelineKindAudio {
		t.Fatalf("pipeline = %#v", pipeline)
	}
	var config map[string]any
	if err := json.Unmarshal(pipeline.Config, &config); err != nil {
		t.Fatal(err)
	}
	if config["output_format"] != "mp3" {
		t.Fatalf("pipeline config = %s", pipeline.Config)
	}

	// A later heartbeat must not create a second pipeline or duplicate the
	// association.
	nodes = decodeHeartbeatNodes(t, application)
	if len(nodes) != 1 || len(nodes[0].Pipelines) != 1 {
		t.Fatalf("second heartbeat node = %#v", nodes)
	}
	pipelines, err := storage.ListPipelines(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(pipelines) != 1 {
		t.Fatalf("pipelines = %#v", pipelines)
	}
}

func TestYuE2HeartbeatRespectsManualAndDisabledModes(t *testing.T) {
	tests := []struct {
		name      string
		resource  string
		wantCount int
	}{
		{
			name: "explicit empty pipelines keeps manual mode",
			resource: `{"id":"yue2-main","provider":"yue2","baseUrl":"http://127.0.0.1:18087",` +
				`"pipelines":[],"autoPipelines":false,"enabled":true}`,
			wantCount: 0,
		},
		{
			name: "disabled resource is not registered",
			resource: `{"id":"yue2-main","provider":"yue2","baseUrl":"http://127.0.0.1:18087",` +
				`"pipelines":[],"autoPipelines":true,"enabled":false}`,
			wantCount: 0,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			application, storage := newYuE2TestAPI(t)
			response := performRequest(application, http.MethodPost, "/api/v1/client/heartbeat",
				yue2Heartbeat(test.resource), "client-secret")
			assertStatus(t, response, http.StatusOK)
			pipelines, err := storage.ListPipelines(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if len(pipelines) != test.wantCount {
				t.Fatalf("pipelines = %#v, want %d", pipelines, test.wantCount)
			}
		})
	}
}

func TestYuE2HeartbeatReusesExistingPipeline(t *testing.T) {
	application, storage := newYuE2TestAPI(t)
	createdAt := time.Now().UTC()
	if err := storage.CreatePipeline(t.Context(), model.Pipeline{
		Name: yue2DefaultPipelineName, Kind: model.PipelineKindAudio, Provider: model.ProviderYuE2,
		Description: "hand written", Config: json.RawMessage(`{"output_format":"wav24","steps":24}`),
		CreatedAt: createdAt, UpdatedAt: createdAt,
	}); err != nil {
		t.Fatal(err)
	}

	nodes := decodeHeartbeatNodes(t, application)
	if len(nodes) != 1 || !slices.Contains(nodes[0].Pipelines, yue2DefaultPipelineName) {
		t.Fatalf("node pipelines = %#v", nodes)
	}
	pipeline, err := storage.GetPipeline(t.Context(), yue2DefaultPipelineName)
	if err != nil {
		t.Fatal(err)
	}
	if pipeline.Description != "hand written" || string(pipeline.Config) != `{"output_format":"wav24","steps":24}` {
		t.Fatalf("existing pipeline was overwritten: %#v", pipeline)
	}
}

func TestYuE2AutoPipelineDoesNotOverwriteOtherProvider(t *testing.T) {
	application, storage := newYuE2TestAPI(t)
	createdAt := time.Now().UTC()
	if err := storage.CreatePipeline(t.Context(), model.Pipeline{
		Name: yue2DefaultPipelineName, Kind: model.PipelineKindImage, Provider: model.ProviderComfyUI,
		Description: "comfyui", Config: json.RawMessage(`{}`), CreatedAt: createdAt, UpdatedAt: createdAt,
	}); err != nil {
		t.Fatal(err)
	}

	nodes := decodeHeartbeatNodes(t, application)
	if len(nodes) != 1 || slices.Contains(nodes[0].Pipelines, yue2DefaultPipelineName) {
		t.Fatalf("YuE2 resource must not be associated with a ComfyUI pipeline: %#v", nodes)
	}
	pipeline, err := storage.GetPipeline(t.Context(), yue2DefaultPipelineName)
	if err != nil {
		t.Fatal(err)
	}
	if pipeline.Provider != model.ProviderComfyUI || pipeline.Kind != model.PipelineKindImage {
		t.Fatalf("pipeline was modified: %#v", pipeline)
	}
}

func TestYuE2DiscoverEndpointRecreatesDefaultPipeline(t *testing.T) {
	application, storage := newYuE2TestAPI(t)
	nodes := decodeHeartbeatNodes(t, application)
	if len(nodes) != 1 {
		t.Fatalf("nodes = %#v", nodes)
	}
	if err := storage.DeletePipeline(t.Context(), yue2DefaultPipelineName); err != nil {
		t.Fatal(err)
	}

	response := performRequest(application, http.MethodPost, "/api/v1/nodes/"+nodes[0].ID+"/discover", "", "admin-secret")
	assertStatus(t, response, http.StatusOK)
	var result struct {
		Pipeline model.Pipeline `json:"pipeline"`
		Status   string         `json:"status"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Pipeline.Name != yue2DefaultPipelineName || result.Status != "imported" {
		t.Fatalf("discover result = %#v", result)
	}
	if _, err := storage.GetPipeline(t.Context(), yue2DefaultPipelineName); err != nil {
		t.Fatal(err)
	}
}

func TestYuE2AutoPipelineSharedAcrossNodes(t *testing.T) {
	application, storage := newYuE2TestAPI(t)
	for _, clientID := range []string{"client-a", "client-b"} {
		body := `{"clientId":"` + clientID + `","hostId":"` + clientID +
			`","agentUrl":"http://127.0.0.1:9100","gpus":[],"resources":[` +
			`{"id":"yue2-main","name":"` + clientID + ` / YuE2","provider":"yue2",` +
			`"baseUrl":"http://127.0.0.1:18087","pipelines":[],"autoPipelines":true,"enabled":true}]}`
		assertStatus(t, performRequest(application, http.MethodPost, "/api/v1/client/heartbeat", body, "client-secret"), http.StatusOK)
	}
	pipelines, err := storage.ListPipelines(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(pipelines) != 1 {
		t.Fatalf("multiple YuE2 nodes must share one pipeline: %#v", pipelines)
	}
	nodes, err := storage.ListNodes(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(nodes) != 2 {
		t.Fatalf("nodes = %#v", nodes)
	}
	for _, node := range nodes {
		if !slices.Contains(node.Pipelines, yue2DefaultPipelineName) {
			t.Fatalf("node %s is not associated: %#v", node.ID, node.Pipelines)
		}
	}
}

func TestYuE2DiscoverEndpointReportsManualMode(t *testing.T) {
	application, _ := newYuE2TestAPI(t)
	response := performRequest(application, http.MethodPost, "/api/v1/client/heartbeat",
		yue2Heartbeat(`{"id":"yue2-main","provider":"yue2","baseUrl":"http://127.0.0.1:18087",`+
			`"pipelines":[],"autoPipelines":false,"enabled":true}`), "client-secret")
	assertStatus(t, response, http.StatusOK)
	var result struct {
		Resources []model.Node `json:"resources"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Resources) != 1 {
		t.Fatalf("resources = %#v", result.Resources)
	}
	response = performRequest(application, http.MethodPost, "/api/v1/nodes/"+result.Resources[0].ID+"/discover", "", "admin-secret")
	assertStatus(t, response, http.StatusOK)
	var discovery struct {
		Status   string   `json:"status"`
		Pipeline any      `json:"pipeline"`
		Warnings []string `json:"warnings"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &discovery); err != nil {
		t.Fatal(err)
	}
	if discovery.Status != "manual" || discovery.Pipeline != nil || len(discovery.Warnings) != 1 {
		t.Fatalf("manual discovery = %#v", discovery)
	}
}
