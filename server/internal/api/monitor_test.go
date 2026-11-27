package api

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mahoujin/server/internal/model"
	"mahoujin/server/internal/provider"
	"mahoujin/server/internal/provider/comfyui"
	"mahoujin/server/internal/scheduler"
	"mahoujin/server/internal/store"
)

func TestClientHeartbeatAndNodeMonitor(t *testing.T) {
	storage, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer storage.Close()
	application := New(storage, scheduler.New(storage, provider.NewRegistry(comfyui.NewClient(), provider.YuE2{}), t.TempDir(), nil), "admin-secret", "", slog.New(slog.DiscardHandler))
	application.SetClientToken("client-secret")
	response := performRequest(application, http.MethodPost, "/api/v1/nodes",
		`{"name":"PC A","provider":"comfyui","baseUrl":"http://127.0.0.1:8188","hostId":"host-a","pipelines":[],"enabled":true}`, "admin-secret")
	assertStatus(t, response, http.StatusCreated)
	var node model.Node
	if err := json.Unmarshal(response.Body.Bytes(), &node); err != nil {
		t.Fatal(err)
	}
	contractExample, err := os.ReadFile("../../../contracts/client-heartbeat.v1.example.json")
	if err != nil {
		t.Fatal(err)
	}
	body := string(contractExample)
	assertStatus(t, performRequest(application, http.MethodPost, "/api/v1/client/heartbeat", body, ""), http.StatusUnauthorized)
	assertStatus(t, performRequest(application, http.MethodPost, "/api/v1/client/heartbeat", body, "admin-secret"), http.StatusUnauthorized)
	assertStatus(t, performRequest(application, http.MethodPost, "/api/v1/client/heartbeat", body, "client-secret"), http.StatusOK)
	assertStatus(t, performRequest(application, http.MethodGet, "/api/v1/summary", "", "client-secret"), http.StatusUnauthorized)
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
