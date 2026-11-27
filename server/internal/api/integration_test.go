package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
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
	nodeBody := `{"name":"node","provider":"comfyui","baseUrl":"` + comfy.URL + `","hostId":"host-a","pipelines":["image"],"enabled":true}`
	assertStatus(t, performRequest(application, http.MethodPost, "/api/v1/nodes", nodeBody, "secret"), http.StatusCreated)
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
