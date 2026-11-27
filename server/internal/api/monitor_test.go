package api

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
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

func TestClientHeartbeatRegistersAndRemovesResources(t *testing.T) {
	storage, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer storage.Close()
	application := New(storage, scheduler.New(storage, provider.NewRegistry(comfyui.NewClient(), provider.YuE2{}), t.TempDir(), nil), "admin-secret", "", slog.New(slog.DiscardHandler))
	application.SetClientToken("client-secret")
	contractExample, err := os.ReadFile("../../../contracts/client-heartbeat.v1.example.json")
	if err != nil {
		t.Fatal(err)
	}
	body := string(contractExample)
	assertStatus(t, performRequest(application, http.MethodPost, "/api/v1/client/heartbeat", body, ""), http.StatusUnauthorized)
	assertStatus(t, performRequest(application, http.MethodPost, "/api/v1/client/heartbeat", body, "admin-secret"), http.StatusUnauthorized)
	assertStatus(t, performRequest(application, http.MethodPost, "/api/v1/client/heartbeat", body, "client-secret"), http.StatusOK)

	response := performRequest(application, http.MethodGet, "/api/v1/nodes", "", "admin-secret")
	assertStatus(t, response, http.StatusOK)
	var nodes struct {
		Items []model.Node `json:"items"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &nodes); err != nil {
		t.Fatal(err)
	}
	if len(nodes.Items) != 1 {
		t.Fatalf("nodes = %#v", nodes.Items)
	}
	node := nodes.Items[0]
	if node.ClientID != "client-a" || node.ResourceID != "comfyui-main" || node.LocalURL != "http://127.0.0.1:8188" {
		t.Fatalf("node = %#v", node)
	}
	if node.BaseURL != store.ResourceURL("http://192.168.1.11:9100", "comfyui-main") {
		t.Fatalf("node is not routed through the agent: %q", node.BaseURL)
	}
	if node.LastHeartbeatAt == nil || node.Health != model.HealthUnknown {
		t.Fatalf("node heartbeat state = %#v", node)
	}
	assertStatus(t, performRequest(application, http.MethodGet, "/api/v1/nodes/"+node.ID+"/monitor", "", "client-secret"), http.StatusUnauthorized)

	response = performRequest(application, http.MethodGet, "/api/v1/nodes/"+node.ID+"/monitor", "", "admin-secret")
	assertStatus(t, response, http.StatusOK)
	var result struct {
		Monitor *model.HostMonitor `json:"monitor"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Monitor == nil || result.Monitor.Stale || len(result.Monitor.GPUs) != 1 || *result.Monitor.GPUs[0].Utilization != 42 {
		t.Fatalf("monitor = %#v", result.Monitor)
	}

	// A client that reports no resources removes every resource it used to own.
	empty := map[string]any{"clientId": "client-a", "hostId": "host-a", "agentUrl": "http://192.168.1.11:9100", "gpus": []any{}}
	encoded, _ := json.Marshal(empty)
	assertStatus(t, performRequest(application, http.MethodPost, "/api/v1/client/heartbeat", string(encoded), "client-secret"), http.StatusOK)
	response = performRequest(application, http.MethodGet, "/api/v1/nodes", "", "admin-secret")
	var remaining struct {
		Items []model.Node `json:"items"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &remaining); err != nil {
		t.Fatal(err)
	}
	if len(remaining.Items) != 0 {
		t.Fatalf("resource was not removed: %#v", remaining.Items)
	}
}

func TestClientHeartbeatWarnsAboutUnknownPipeline(t *testing.T) {
	storage, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer storage.Close()
	application := New(storage, scheduler.New(storage, provider.NewRegistry(comfyui.NewClient(), provider.YuE2{}), t.TempDir(), nil), "admin-secret", "", slog.New(slog.DiscardHandler))
	application.SetClientToken("client-secret")
	body := `{"clientId":"client-a","hostId":"host-a","agentUrl":"http://127.0.0.1:9100","gpus":[],"resources":[{"id":"comfyui","provider":"comfyui","baseUrl":"http://127.0.0.1:8188","pipelines":["missing"],"enabled":true}]}`
	response := performRequest(application, http.MethodPost, "/api/v1/client/heartbeat", body, "client-secret")
	assertStatus(t, response, http.StatusOK)
	var result struct {
		Warnings []string `json:"warnings"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Warnings) != 1 || !strings.Contains(result.Warnings[0], "missing") {
		t.Fatalf("warnings = %#v", result.Warnings)
	}
}

func TestClientHeartbeatDisabled(t *testing.T) {
	storage, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer storage.Close()
	application := New(storage, scheduler.New(storage, provider.NewRegistry(comfyui.NewClient(), provider.YuE2{}), t.TempDir(), nil), "admin-secret", "", nil)
	response := performRequest(application, http.MethodPost, "/api/v1/client/heartbeat", `{"clientId":"client-a","hostId":"host-a","gpus":[]}`, "client-secret")
	assertStatus(t, response, http.StatusServiceUnavailable)
}

func TestClientMonitorMarksStaleSnapshots(t *testing.T) {
	monitor := newClientMonitor()
	monitor.record(model.ClientHeartbeat{ClientID: "client-a", HostID: "host-a", GPUs: []model.GPUMetrics{}}, time.Now().Add(-time.Minute))
	snapshot := monitor.snapshot("host-a", time.Now())
	if snapshot == nil || !snapshot.Stale {
		t.Fatalf("snapshot = %#v", snapshot)
	}
}
