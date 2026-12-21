package api

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mahoujin/client/provider/comfyui"
	"mahoujin/server/internal/model"
	"mahoujin/server/internal/provider"
	"mahoujin/server/internal/scheduler"
	"mahoujin/server/internal/store"
)

func TestClientHeartbeatRegistersAndRemovesResources(t *testing.T) {
	storage, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer storage.Close()
	application := New(storage, scheduler.New(storage, provider.NewRegistry(comfyui.Definition(comfyui.NewClient())), t.TempDir(), nil), "admin-secret", "", slog.New(slog.DiscardHandler))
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
	if node.ClientID != "client-a" || node.ResourceID != "comfyui-main" {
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
		Monitor *model.ClientMonitor `json:"monitor"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Monitor == nil || result.Monitor.Stale || len(result.Monitor.GPUs) != 1 || *result.Monitor.GPUs[0].Utilization != 42 {
		t.Fatalf("monitor = %#v", result.Monitor)
	}
	if result.Monitor.ClientID != "client-a" || len(result.Monitor.Resources) != 1 || result.Monitor.Resources[0].ID != "comfyui-main" {
		t.Fatalf("client monitor content = %#v", result.Monitor)
	}
	if system := result.Monitor.System; system == nil || system.CPUUtilization == nil || *system.CPUUtilization != 37.5 ||
		system.MemoryTotal != 34359738368 || system.MemoryUsed != 21474836480 {
		t.Fatalf("system metrics = %#v", system)
	}

	var clients struct {
		Items []model.ClientView `json:"items"`
	}
	if err := json.Unmarshal(performRequest(application, http.MethodGet, "/api/v1/clients", "", "admin-secret").Body.Bytes(), &clients); err != nil {
		t.Fatal(err)
	}
	if len(clients.Items) != 1 {
		t.Fatalf("clients = %#v", clients.Items)
	}
	if client := clients.Items[0]; !client.Online || client.ResourceCount != 1 || client.PipelineCount != 1 ||
		len(client.Resources) != 1 || client.Resources[0].ID != "comfyui-main" || len(client.GPUs) != 1 ||
		client.System == nil || *client.System.CPUUtilization != 37.5 {
		t.Fatalf("client view = %#v", client)
	}

	// A client that reports no resources removes every resource it used to own.
	empty := map[string]any{"clientId": "client-a", "hostId": "host-a", "workerUrl": "http://192.168.1.11:9100", "gpus": []any{}}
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

	// A client with zero resources still counts as an online client.
	if err := json.Unmarshal(performRequest(application, http.MethodGet, "/api/v1/clients", "", "admin-secret").Body.Bytes(), &clients); err != nil {
		t.Fatal(err)
	}
	if len(clients.Items) != 1 || !clients.Items[0].Online || clients.Items[0].ResourceCount != 0 || clients.Items[0].PipelineCount != 0 {
		t.Fatalf("client without resources = %#v", clients.Items)
	}
}

func TestClientHeartbeatRejectsNamesWithoutDefinitions(t *testing.T) {
	storage, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer storage.Close()
	application := New(storage, scheduler.New(storage, provider.NewRegistry(comfyui.Definition(comfyui.NewClient())), t.TempDir(), nil), "admin-secret", "", slog.New(slog.DiscardHandler))
	application.SetClientToken("client-secret")
	body := `{"clientId":"client-a","hostId":"host-a","workerUrl":"http://127.0.0.1:9100","gpus":[],"resources":[{"id":"comfyui","provider":"comfyui","capacity":1,"capability":{"id":"comfyui","label":"ComfyUI","target":"host","kinds":["image","audio","3d"],"discovery":false,"fileUpload":true},"binding":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","pipelines":["missing"],"enabled":true}]}`
	response := performRequest(application, http.MethodPost, "/api/v1/client/heartbeat", body, "client-secret")
	assertStatus(t, response, http.StatusBadRequest)
}

func TestClientHeartbeatValidatesSystemMetrics(t *testing.T) {
	storage, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer storage.Close()
	application := New(storage, scheduler.New(storage, provider.NewRegistry(comfyui.Definition(comfyui.NewClient())), t.TempDir(), nil), "admin-secret", "", slog.New(slog.DiscardHandler))
	application.SetClientToken("client-secret")

	invalid := []string{
		`{"clientId":"client-a","hostId":"host-a","gpus":[],"system":{"cpuUtilization":120,"memoryTotal":100,"memoryUsed":10}}`,
		`{"clientId":"client-a","hostId":"host-a","gpus":[],"system":{"cpuUtilization":10,"memoryTotal":100,"memoryUsed":120}}`,
		`{"clientId":"client-a","hostId":"host-a","gpus":[],"system":{"cpuUtilization":10,"memoryTotal":100,"memoryUsed":-1}}`,
	}
	for _, body := range invalid {
		assertStatus(t, performRequest(application, http.MethodPost, "/api/v1/client/heartbeat", body, "client-secret"), http.StatusBadRequest)
	}

	valid := `{"clientId":"client-a","hostId":"host-a","gpus":[],"system":{"cpuUtilization":null,"memoryTotal":100,"memoryUsed":40}}`
	assertStatus(t, performRequest(application, http.MethodPost, "/api/v1/client/heartbeat", valid, "client-secret"), http.StatusOK)
}

func TestClientHeartbeatDisabled(t *testing.T) {
	storage, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer storage.Close()
	application := New(storage, scheduler.New(storage, provider.NewRegistry(comfyui.Definition(comfyui.NewClient())), t.TempDir(), nil), "admin-secret", "", nil)
	response := performRequest(application, http.MethodPost, "/api/v1/client/heartbeat", `{"clientId":"client-a","hostId":"host-a","gpus":[]}`, "client-secret")
	assertStatus(t, response, http.StatusServiceUnavailable)
}

func TestClientMonitorMarksStaleSnapshots(t *testing.T) {
	monitor := newClientMonitor()
	monitor.record(model.ClientHeartbeat{ClientID: "client-a", HostID: "host-a", GPUs: []model.GPUMetrics{}}, time.Now().Add(-time.Minute), "10.0.0.9")
	snapshot := monitor.snapshot("client-a", time.Now())
	if snapshot == nil || !snapshot.Stale {
		t.Fatalf("snapshot = %#v", snapshot)
	}
	if monitor.snapshot("host-a", time.Now()) != nil {
		t.Fatal("hostId must not be used as the monitor key")
	}
}

func TestClientsAreKeyedByClientIDAndReportPipelineCounts(t *testing.T) {
	storage, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer storage.Close()
	application := New(storage, scheduler.New(storage, provider.NewRegistry(comfyui.Definition(comfyui.NewClient())), t.TempDir(), nil), "admin-secret", "", slog.New(slog.DiscardHandler))
	application.SetClientToken("client-secret")
	first := `{"clientId":"client-a","hostId":"host-shared","workerUrl":"http://127.0.0.1:9100","gpus":[{"index":0,"name":"GPU 0","utilization":10,"memoryTotal":100,"memoryUsed":10,"memoryFree":90,"temperature":40}],"resources":[{"id":"comfyui","provider":"comfyui","capacity":1,"capability":{"id":"comfyui","label":"ComfyUI","target":"host","kinds":["image","audio","3d"],"discovery":false,"fileUpload":true},"binding":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","publications":[{"name":"image","digest":"166359823895783c010ff09701f9155893108808060ce019f8fbc638cc65b0ee","definition":{"name":"image","kind":"image","provider":"comfyui","description":"Test image","config":{"workflow":{"1":{"class_type":"Test","inputs":{}}}}}}],"enabled":true}]}`
	second := `{"clientId":"client-b","hostId":"host-shared","workerUrl":"http://127.0.0.1:9101","gpus":[{"index":0,"name":"GPU 0","utilization":20,"memoryTotal":100,"memoryUsed":20,"memoryFree":80,"temperature":41}],"resources":[{"id":"comfyui","provider":"comfyui","capacity":1,"capability":{"id":"comfyui","label":"ComfyUI","target":"host","kinds":["image","audio","3d"],"discovery":false,"fileUpload":true},"binding":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","publications":[{"name":"image","digest":"166359823895783c010ff09701f9155893108808060ce019f8fbc638cc65b0ee","definition":{"name":"image","kind":"image","provider":"comfyui","description":"Test image","config":{"workflow":{"1":{"class_type":"Test","inputs":{}}}}}},{"name":"audio","digest":"17f4fbb1f8d374a51dd155f2dc407a071f5dd3d09b7a10aed8904a5bc21bc81d","definition":{"name":"audio","kind":"audio","provider":"comfyui","description":"Test audio","config":{"workflow":{"1":{"class_type":"Test","inputs":{}}}}}}],"enabled":true},{"id":"secondary","provider":"comfyui","capacity":1,"capability":{"id":"comfyui","label":"ComfyUI","target":"host","kinds":["image","audio","3d"],"discovery":false,"fileUpload":true},"binding":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","enabled":false}]}`
	assertStatus(t, performRequest(application, http.MethodPost, "/api/v1/client/heartbeat", first, "client-secret"), http.StatusOK)
	assertStatus(t, performRequest(application, http.MethodPost, "/api/v1/client/heartbeat", second, "client-secret"), http.StatusOK)

	var clients struct {
		Items []model.ClientView `json:"items"`
	}
	if err := json.Unmarshal(performRequest(application, http.MethodGet, "/api/v1/clients", "", "admin-secret").Body.Bytes(), &clients); err != nil {
		t.Fatal(err)
	}
	if len(clients.Items) != 2 {
		t.Fatalf("clients = %#v", clients.Items)
	}
	byID := make(map[string]model.ClientView, len(clients.Items))
	for _, client := range clients.Items {
		byID[client.ClientID] = client
	}
	if client := byID["client-a"]; !client.Online || client.ResourceCount != 1 || client.PipelineCount != 1 || *client.GPUs[0].Utilization != 10 {
		t.Fatalf("client-a = %#v", client)
	}
	if client := byID["client-b"]; !client.Online || client.ResourceCount != 2 || client.PipelineCount != 2 || *client.GPUs[0].Utilization != 20 {
		t.Fatalf("client-b = %#v", client)
	}
	if monitor := application.monitor.snapshot("client-a", time.Now()); monitor == nil || *monitor.GPUs[0].Utilization != 10 {
		t.Fatalf("client-a monitor was overwritten: %#v", monitor)
	}
}

func TestSummaryCountsClientsOnlineAndRecentlyDisconnected(t *testing.T) {
	storage, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer storage.Close()
	application := New(storage, scheduler.New(storage, provider.NewRegistry(comfyui.Definition(comfyui.NewClient())), t.TempDir(), nil), "admin-secret", "", slog.New(slog.DiscardHandler))
	application.monitor.record(model.ClientHeartbeat{ClientID: "client-online", HostID: "host-a"}, time.Now(), "10.0.0.8")
	application.monitor.record(model.ClientHeartbeat{
		ClientID: "client-stale", HostID: "host-b",
		Resources: []model.ClientResource{{ID: "comfyui", Provider: model.ProviderComfyUI, Pipelines: []string{"image"}, Enabled: true}},
	}, time.Now().Add(-time.Minute), "10.0.0.9")

	var clients struct {
		Items []model.ClientView `json:"items"`
	}
	if err := json.Unmarshal(performRequest(application, http.MethodGet, "/api/v1/clients", "", "admin-secret").Body.Bytes(), &clients); err != nil {
		t.Fatal(err)
	}
	var stale *model.ClientView
	onlinePeer := ""
	for index := range clients.Items {
		if clients.Items[index].ClientID == "client-stale" {
			stale = &clients.Items[index]
		}
		if clients.Items[index].ClientID == "client-online" {
			onlinePeer = clients.Items[index].PeerIP
		}
	}
	if len(clients.Items) != 2 || stale == nil || stale.Online || len(stale.Resources) != 1 ||
		stale.Resources[0].Health != model.HealthOffline || stale.ResourceCount != 1 || stale.PipelineCount != 1 {
		t.Fatalf("stale client view = %#v", clients.Items)
	}
	if onlinePeer != "10.0.0.8" {
		t.Fatalf("online client peerIp = %q", onlinePeer)
	}

	var summary model.Summary
	response := performRequest(application, http.MethodGet, "/api/v1/summary", "", "admin-secret")
	assertStatus(t, response, http.StatusOK)
	if err := json.Unmarshal(response.Body.Bytes(), &summary); err != nil {
		t.Fatal(err)
	}
	if summary.Clients.Total != 2 || summary.Clients.Online != 1 {
		t.Fatalf("summary clients = %#v", summary.Clients)
	}
}
