package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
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

func TestAPIComfyUIJobAndArtifactEndToEnd(t *testing.T) {
	comfy := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/system_stats":
			writer.Write([]byte(`{}`))
		case "/prompt":
			writer.Write([]byte(`{"prompt_id":"remote-1"}`))
		case "/history/remote-1":
			writer.Write([]byte(`{"remote-1":{"status":{"status_str":"success","completed":true},"outputs":{"9":{"images":[{"filename":"result.png","subfolder":"","type":"output"}]}}}}`))
		case "/view":
			writer.Header().Set("Content-Type", "image/png")
			writer.Write([]byte("fake-png"))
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
	comfyClient := &comfyui.Client{HTTPClient: comfy.Client(), PollInterval: time.Millisecond}
	providers := provider.NewRegistry(comfyClient, provider.YuE2{})
	jobs := scheduler.New(storage, providers, t.TempDir(), slog.New(slog.DiscardHandler))
	application := New(storage, jobs, "secret", "", slog.New(slog.DiscardHandler))
	runContext, cancel := context.WithCancel(context.Background())
	runDone := make(chan error, 1)
	go func() { runDone <- jobs.Run(runContext) }()
	defer func() {
		cancel()
		if err := <-runDone; err != nil {
			t.Error(err)
		}
	}()

	pipeline := `{"name":"image","kind":"image","provider":"comfyui","config":{"workflow":{"1":{"class_type":"Test","inputs":{"text":"{{prompt}}"}}}}}`
	assertStatus(t, performRequest(application, http.MethodPost, "/api/v1/pipelines", pipeline, "secret"), http.StatusCreated)
	now := time.Now()
	if err := storage.CreateNode(context.Background(), model.Node{
		ID: "node-a", Name: "node", Provider: model.ProviderComfyUI, BaseURL: comfy.URL, LocalURL: comfy.URL,
		HostID: "host-a", ClientID: "client-a", ResourceID: "comfyui", AgentURL: comfy.URL,
		Pipelines: []string{"image"}, Enabled: true, Health: model.HealthUnknown, CreatedAt: now, UpdatedAt: now,
		LastHeartbeatAt: &now,
	}); err != nil {
		t.Fatal(err)
	}
	response := performRequest(application, http.MethodGet, "/api/v1/nodes", "", "secret")
	var nodes struct {
		Items []model.Node `json:"items"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &nodes); err != nil {
		t.Fatal(err)
	}
	if len(nodes.Items) != 1 {
		t.Fatalf("nodes=%#v", nodes)
	}
	if err := jobs.CheckNode(context.Background(), nodes.Items[0].ID); err != nil {
		t.Fatal(err)
	}
	jobBody := `{"pipeline":"image","input":{"prompt":"test"},"maxAttempts":1}`
	assertStatus(t, performRequestWithKey(application, http.MethodPost, "/api/v1/jobs", jobBody, "secret", "e2e"), http.StatusAccepted)
	var job model.Job
	if err := json.Unmarshal(performRequestWithKey(application, http.MethodPost, "/api/v1/jobs", jobBody, "secret", "e2e").Body.Bytes(), &job); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for job.Status != model.JobSucceeded {
		if time.Now().After(deadline) {
			t.Fatalf("job did not succeed: %#v", job)
		}
		time.Sleep(10 * time.Millisecond)
		response := performRequest(application, http.MethodGet, "/api/v1/jobs/"+job.ID, "", "secret")
		if err := json.Unmarshal(response.Body.Bytes(), &job); err != nil {
			t.Fatal(err)
		}
		if job.Status == model.JobFailed || job.Status == model.JobCancelled {
			t.Fatalf("job ended unexpectedly: %#v", job)
		}
	}
	if len(job.Artifacts) != 1 {
		t.Fatalf("artifacts=%#v", job.Artifacts)
	}
	assertStatus(t, performRequest(application, http.MethodGet, job.Artifacts[0].URL, "", ""), http.StatusUnauthorized)
	artifact := performRequest(application, http.MethodGet, job.Artifacts[0].URL, "", "secret")
	assertStatus(t, artifact, http.StatusOK)
	if artifact.Body.String() != "fake-png" {
		t.Fatalf("artifact body=%q", artifact.Body.String())
	}
}

// TestAPIJobThroughClientAgent exercises the production path: the heartbeat
// registers a resource, the server probes and submits through an authenticated
// agent proxy, and artifacts are downloaded back through that proxy.
func TestAPIJobThroughClientAgent(t *testing.T) {
	comfy := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/system_stats":
			writer.Write([]byte(`{}`))
		case "/prompt":
			writer.Write([]byte(`{"prompt_id":"remote-agent"}`))
		case "/history/remote-agent":
			writer.Write([]byte(`{"remote-agent":{"status":{"status_str":"success","completed":true},"outputs":{"9":{"images":[{"filename":"agent.png","subfolder":"","type":"output"}]}}}}`))
		case "/view":
			writer.Write([]byte("agent-png"))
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
	comfyClient := &comfyui.Client{HTTPClient: provider.NewAgentHTTPClient("client-secret"), PollInterval: time.Millisecond}
	jobs := scheduler.New(storage, provider.NewRegistry(comfyClient, provider.YuE2{}), t.TempDir(), slog.New(slog.DiscardHandler))
	application := New(storage, jobs, "secret", "", slog.New(slog.DiscardHandler))
	application.SetClientToken("client-secret")
	runContext, cancel := context.WithCancel(context.Background())
	runDone := make(chan error, 1)
	go func() { runDone <- jobs.Run(runContext) }()
	defer func() {
		cancel()
		if err := <-runDone; err != nil {
			t.Error(err)
		}
	}()

	pipeline := `{"name":"image","kind":"image","provider":"comfyui","config":{"workflow":{"1":{"class_type":"Test","inputs":{"text":"{{prompt}}"}}}}}`
	assertStatus(t, performRequest(application, http.MethodPost, "/api/v1/pipelines", pipeline, "secret"), http.StatusCreated)
	heartbeatBody := `{"clientId":"client-a","hostId":"host-a","agentUrl":"` + agent.URL +
		`","gpus":[],"resources":[{"id":"comfyui","name":"ComfyUI","provider":"comfyui","baseUrl":"` + comfy.URL +
		`","pipelines":["image"],"enabled":true}]}`
	assertStatus(t, performRequest(application, http.MethodPost, "/api/v1/client/heartbeat", heartbeatBody, "client-secret"), http.StatusOK)

	var nodes struct {
		Items []model.Node `json:"items"`
	}
	if err := json.Unmarshal(performRequest(application, http.MethodGet, "/api/v1/nodes", "", "secret").Body.Bytes(), &nodes); err != nil {
		t.Fatal(err)
	}
	if len(nodes.Items) != 1 {
		t.Fatalf("nodes = %#v", nodes.Items)
	}
	if err := jobs.CheckNode(context.Background(), nodes.Items[0].ID); err != nil {
		t.Fatal(err)
	}
	jobBody := `{"pipeline":"image","input":{"prompt":"test"},"maxAttempts":1}`
	assertStatus(t, performRequestWithKey(application, http.MethodPost, "/api/v1/jobs", jobBody, "secret", "agent-e2e"), http.StatusAccepted)
	var job model.Job
	if err := json.Unmarshal(performRequestWithKey(application, http.MethodPost, "/api/v1/jobs", jobBody, "secret", "agent-e2e").Body.Bytes(), &job); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for job.Status != model.JobSucceeded {
		if time.Now().After(deadline) {
			t.Fatalf("job did not succeed through agent: %#v", job)
		}
		time.Sleep(10 * time.Millisecond)
		if err := json.Unmarshal(performRequest(application, http.MethodGet, "/api/v1/jobs/"+job.ID, "", "secret").Body.Bytes(), &job); err != nil {
			t.Fatal(err)
		}
	}
	if len(job.Artifacts) != 1 {
		t.Fatalf("artifacts = %#v", job.Artifacts)
	}
	artifact := performRequest(application, http.MethodGet, job.Artifacts[0].URL, "", "secret")
	assertStatus(t, artifact, http.StatusOK)
	if artifact.Body.String() != "agent-png" {
		t.Fatalf("artifact body = %q", artifact.Body.String())
	}
}
