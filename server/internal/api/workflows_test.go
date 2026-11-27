package api

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"mahoujin/server/internal/model"
	"mahoujin/server/internal/provider"
	"mahoujin/server/internal/provider/comfyui"
	"mahoujin/server/internal/scheduler"
	"mahoujin/server/internal/store"
)

func TestUploadWorkflowWritesAndImports(t *testing.T) {
	workflows := map[string]string{}
	comfy := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch {
		case request.URL.Path == "/object_info":
			writer.Write([]byte(`{"CheckpointLoaderSimple":{"input":{"required":{"ckpt_name":[["model.safetensors","other.safetensors"]]}}}}`))
		case request.URL.Path == "/system_stats":
			writer.Write([]byte(`{"system":{"os":"linux"},"devices":[]}`))
		case request.URL.Path == "/api/userdata" && request.Method == http.MethodGet:
			names := make([]string, 0, len(workflows))
			for name := range workflows {
				names = append(names, name)
			}
			sort.Strings(names)
			pairs := make([][]string, 0, len(names))
			for _, name := range names {
				pairs = append(pairs, []string{name, name})
			}
			_ = json.NewEncoder(writer).Encode(pairs)
		case strings.HasPrefix(request.URL.Path, "/api/userdata/workflows/"):
			name := strings.TrimPrefix(request.URL.Path, "/api/userdata/workflows/")
			switch request.Method {
			case http.MethodPost:
				if _, exists := workflows[name]; exists && request.URL.Query().Get("overwrite") == "false" {
					writer.WriteHeader(http.StatusConflict)
					return
				}
				body, _ := io.ReadAll(request.Body)
				workflows[name] = string(body)
				writer.WriteHeader(http.StatusOK)
			case http.MethodGet:
				body, exists := workflows[name]
				if !exists {
					http.NotFound(writer, request)
					return
				}
				writer.Write([]byte(body))
			default:
				writer.WriteHeader(http.StatusMethodNotAllowed)
			}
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
	logger := slog.New(slog.DiscardHandler)
	comfyClient := &comfyui.Client{HTTPClient: comfy.Client()}
	application := New(storage, scheduler.New(storage, provider.NewRegistry(comfyClient, provider.YuE2{}), t.TempDir(), logger), "secret", "", logger)
	now := time.Now()
	node := model.Node{
		ID: store.NodeID("client-a", "comfyui"), Name: "PC A", Provider: model.ProviderComfyUI,
		BaseURL: comfy.URL, LocalURL: comfy.URL, HostID: "host-a", ClientID: "client-a", ResourceID: "comfyui",
		AgentURL: comfy.URL, AutoPipelines: true, Enabled: true, Health: model.HealthUnknown,
		CreatedAt: now, UpdatedAt: now,
	}
	if err := storage.CreateNode(t.Context(), node); err != nil {
		t.Fatal(err)
	}

	body := `{"name":"ai-image","workflow":{"1":{"class_type":"CheckpointLoaderSimple","inputs":{"ckpt_name":"model.safetensors"}}},"overwrite":false,"discover":true}`
	response := performRequest(application, http.MethodPost, "/api/v1/nodes/"+node.ID+"/workflows", body, "secret")
	assertStatus(t, response, http.StatusOK)
	var result struct {
		Node     model.Node `json:"node"`
		Workflow struct {
			Name         string `json:"name"`
			Path         string `json:"path"`
			Pipeline     string `json:"pipeline"`
			ImportStatus string `json:"importStatus"`
		} `json:"workflow"`
		Imported int `json:"imported"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Workflow.Name != "ai-image.json" || result.Workflow.Path != "workflows/ai-image.json" ||
		result.Workflow.Pipeline != "comfyui-ai-image" || result.Workflow.ImportStatus != "imported" {
		t.Fatalf("workflow result = %#v", result)
	}
	if result.Imported != 1 || !containsString(result.Node.Pipelines, "comfyui-ai-image") {
		t.Fatalf("node result = %#v", result.Node)
	}
	if _, exists := workflows["ai-image.json"]; !exists {
		t.Fatalf("workflow was not written: %#v", workflows)
	}

	// Existing file requires overwrite=true.
	response = performRequest(application, http.MethodPost, "/api/v1/nodes/"+node.ID+"/workflows", body, "secret")
	assertStatus(t, response, http.StatusConflict)
	updatedBody := `{"name":"ai-image","workflow":{"1":{"class_type":"CheckpointLoaderSimple","inputs":{"ckpt_name":"other.safetensors"}}},"overwrite":true,"discover":true}`
	response = performRequest(application, http.MethodPost, "/api/v1/nodes/"+node.ID+"/workflows", updatedBody, "secret")
	assertStatus(t, response, http.StatusOK)
	if !strings.Contains(workflows["ai-image.json"], "other.safetensors") {
		t.Fatalf("workflow was not updated: %s", workflows["ai-image.json"])
	}

	// UI Format and path traversal names are rejected before writing.
	uiBody := `{"name":"ui-workflow","workflow":{"nodes":[],"links":[]}}`
	assertStatus(t, performRequest(application, http.MethodPost, "/api/v1/nodes/"+node.ID+"/workflows", uiBody, "secret"), http.StatusBadRequest)
	escapeBody := `{"name":"../escape","workflow":{"1":{"class_type":"CheckpointLoaderSimple","inputs":{}}}}`
	assertStatus(t, performRequest(application, http.MethodPost, "/api/v1/nodes/"+node.ID+"/workflows", escapeBody, "secret"), http.StatusBadRequest)
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}
