package api

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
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
	providers := provider.NewRegistry(comfyClient)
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

func newAgentAPI(t *testing.T, handler http.HandlerFunc) (application *API, agentURL, comfyURL string) {
	t.Helper()
	comfy := httptest.NewServer(handler)
	t.Cleanup(comfy.Close)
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
	t.Cleanup(agent.Close)

	storage, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { storage.Close() })
	comfyClient := &comfyui.Client{HTTPClient: provider.NewAgentHTTPClient("client-secret"), PollInterval: time.Millisecond}
	jobs := scheduler.New(storage, provider.NewRegistry(comfyClient), t.TempDir(), slog.New(slog.DiscardHandler))
	application = New(storage, jobs, "secret", "", slog.New(slog.DiscardHandler))
	application.SetClientToken("client-secret")
	runDone := make(chan error, 1)
	go func() { runDone <- jobs.Run(t.Context()) }()
	t.Cleanup(func() {
		if err := <-runDone; err != nil {
			t.Error(err)
		}
	})
	return application, agent.URL, comfy.URL
}

// TestAPIJobThroughClientAgent exercises the production path: the heartbeat
// registers a resource, the server probes and submits through an authenticated
// agent proxy, and artifacts are downloaded back through that proxy.
func TestAPIJobThroughClientAgent(t *testing.T) {
	application, agentURL, comfyURL := newAgentAPI(t, func(writer http.ResponseWriter, request *http.Request) {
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
	})

	pipeline := `{"name":"image","kind":"image","provider":"comfyui","config":{"workflow":{"1":{"class_type":"Test","inputs":{"text":"{{prompt}}"}}}}}`
	assertStatus(t, performRequest(application, http.MethodPost, "/api/v1/pipelines", pipeline, "secret"), http.StatusCreated)
	heartbeatBody := `{"clientId":"client-a","hostId":"host-a","agentUrl":"` + agentURL +
		`","gpus":[],"resources":[{"id":"comfyui","name":"ComfyUI","provider":"comfyui","baseUrl":"` + comfyURL +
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
	if err := application.scheduler.CheckNode(t.Context(), nodes.Items[0].ID); err != nil {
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

func TestAPIComfyUIAudioThroughClientAgent(t *testing.T) {
	workflow, err := os.ReadFile("../../../tools/sfx/comfyui-stable-audio-sfx.workflow.json")
	if err != nil {
		t.Fatal(err)
	}
	input, err := os.ReadFile("../../../tools/sfx/test.input.json")
	if err != nil {
		t.Fatal(err)
	}
	const audio = "ID3-test-mp3"
	application, agentURL, comfyURL := newAgentAPI(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /system_stats", "GET /object_info":
			io.WriteString(w, `{}`)
		case "GET /api/userdata":
			io.WriteString(w, `["stable-audio-sfx.json"]`)
		case "GET /api/userdata/workflows/stable-audio-sfx.json":
			w.Write(workflow)
		case "POST /prompt":
			var payload struct {
				Prompt map[string]struct {
					Inputs map[string]any `json:"inputs"`
				} `json:"prompt"`
			}
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || payload.Prompt["11"].Inputs["seconds"] != float64(2) ||
				payload.Prompt["20"].Inputs["filename_prefix"] != "audio/sfx/sfx-test" {
				t.Errorf("unexpected audio prompt: %+v err=%v", payload, err)
			}
			io.WriteString(w, `{"prompt_id":"sfx"}`)
		case "GET /history/sfx":
			io.WriteString(w, `{"sfx":{"status":{"status_str":"success","completed":true},"outputs":{"20":{"audio":[{"filename":"sfx-test_00001_.mp3","subfolder":"audio/sfx","type":"output"}]}}}}`)
		case "GET /view":
			q := r.URL.Query()
			if q.Get("filename") != "sfx-test_00001_.mp3" || q.Get("subfolder") != "audio/sfx" || q.Get("type") != "output" {
				t.Errorf("incorrect audio reference: %v", q)
			}
			io.WriteString(w, audio)
		default:
			http.NotFound(w, r)
		}
	})

	const discovered = "comfyui-stable-audio-sfx"
	t.Run("manual", func(t *testing.T) {
		body := `{"name":"manual-sfx","provider":"comfyui","kind":"audio","config":{"workflow":` + string(workflow) + `}}`
		assertStatus(t, performRequest(application, http.MethodPost, "/api/v1/pipelines", body, "secret"), http.StatusCreated)
		checkAudioPipelineEdit(t, application, "manual-sfx")
	})

	heartbeat := `{"clientId":"pc","hostId":"pc","agentUrl":"` + agentURL + `","resources":[{"id":"comfyui",
		"provider":"comfyui","baseUrl":"` + comfyURL + `","pipelines":["manual-sfx"],"autoPipelines":true,"enabled":true},
		{"id":"retired","provider":"yue2","baseUrl":"http://localhost:8000","pipelines":[],"enabled":true,"autoPipelines":true}]}`
	reply := performRequest(application, http.MethodPost, "/api/v1/client/heartbeat", heartbeat, "client-secret")
	assertStatus(t, reply, http.StatusOK)
	var result struct {
		Resources []model.Node
		Monitor   model.ClientMonitor
		Warnings  []string
	}
	if err := json.Unmarshal(reply.Body.Bytes(), &result); err != nil || len(result.Resources) != 1 || len(result.Monitor.Resources) != 1 ||
		!strings.Contains(strings.Join(result.Warnings, " "), "YuE2") {
		t.Fatalf("mixed heartbeat: %s err=%v", reply.Body, err)
	}
	if _, err := application.store.GetPipeline(t.Context(), "yue2-song"); err != store.ErrNotFound {
		t.Fatalf("retired pipeline recreated: %v", err)
	}
	nodeID := store.NodeID("pc", "comfyui")
	deadline := time.Now().Add(3 * time.Second)
	for {
		node, err := application.store.GetNode(t.Context(), nodeID)
		if err != nil || node.DiscoveryError != "" || time.Now().After(deadline) {
			t.Fatalf("audio discovery failed: %+v err=%v", node, err)
		}
		if slices.Contains(node.DiscoveredPipelines, discovered) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Run("discovered", func(t *testing.T) {
		checkAudioPipelineEdit(t, application, discovered)
	})
	if err := application.scheduler.CheckNode(t.Context(), nodeID); err != nil {
		t.Fatal(err)
	}
	body := `{"pipeline":"` + discovered + `","input":` + string(input) + `}`
	response := performRequestWithKey(application, http.MethodPost, "/api/v1/jobs", body, "secret", "sfx-job")
	assertStatus(t, response, http.StatusAccepted)
	var job model.Job
	if err := json.Unmarshal(response.Body.Bytes(), &job); err != nil {
		t.Fatal(err)
	}
	response = performRequest(application, http.MethodGet, "/api/v1/jobs/"+job.ID+"?wait=3", "", "secret")
	assertStatus(t, response, http.StatusOK)
	if err := json.Unmarshal(response.Body.Bytes(), &job); err != nil || job.Status != model.JobSucceeded ||
		job.Provider != model.ProviderComfyUI || job.Kind != model.PipelineKindAudio || len(job.Artifacts) != 1 {
		t.Fatalf("unexpected audio job: %+v err=%v", job, err)
	}
	artifact := job.Artifacts[0]
	if artifact.Name != "sfx-test.mp3" || artifact.MediaType != "audio/mpeg" || artifact.Size != int64(len(audio)) {
		t.Fatalf("unexpected audio metadata: %+v", artifact)
	}
	assertStatus(t, performRequest(application, http.MethodGet, artifact.URL, "", ""), http.StatusUnauthorized)
	download := performRequest(application, http.MethodGet, artifact.URL, "", "secret")
	assertStatus(t, download, http.StatusOK)
	if download.Header().Get("Content-Type") != artifact.MediaType || !strings.Contains(download.Header().Get("Content-Disposition"), artifact.Name) || download.Body.String() != audio {
		t.Fatalf("unexpected download: %v %q", download.Header(), download.Body.String())
	}
}

func checkAudioPipelineEdit(t *testing.T, application *API, name string) {
	t.Helper()
	p, err := application.store.GetPipeline(t.Context(), name)
	if err != nil || p.Provider != model.ProviderComfyUI || p.Kind != model.PipelineKindAudio {
		t.Fatalf("expected ComfyUI audio pipeline, got %+v err=%v", p, err)
	}
	body := `{"provider":"comfyui","kind":"audio","description":"updated","config":` + string(p.Config) + `}`
	assertStatus(t, performRequest(application, http.MethodPut, "/api/v1/pipelines/"+name, body, "secret"), http.StatusOK)
	updated, err := application.store.GetPipeline(t.Context(), name)
	if err != nil || updated.Description != "updated" || string(updated.Config) != string(p.Config) {
		t.Fatalf("description-only edit: %+v err=%v", updated, err)
	}
}
