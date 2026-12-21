package api

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"mahoujin/client/provider/comfyui"
	"mahoujin/client/worker"
	"mahoujin/server/internal/model"
	"mahoujin/server/internal/provider"
	"mahoujin/server/internal/scheduler"
	"mahoujin/server/internal/store"
)

func TestAuthenticationPublicationAndIdempotentJobs(t *testing.T) {
	storage, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer storage.Close()
	providers := provider.NewRegistry(comfyui.Definition(comfyui.NewClient()))
	jobs := scheduler.New(storage, providers, t.TempDir(), slog.New(slog.NewTextHandler(io.Discard, nil)))
	application := New(storage, jobs, "secret", "", slog.New(slog.NewTextHandler(io.Discard, nil)))

	response := performRequest(application, http.MethodGet, "/api/v1/health", "", "")
	assertStatus(t, response, http.StatusOK)
	response = performRequest(application, http.MethodGet, "/api/v1/summary", "", "")
	assertStatus(t, response, http.StatusUnauthorized)

	nodeBody := startWorker(t, worker.Resource{ID: "comfyui", Provider: "comfyui", Enabled: true, BaseURL: "http://localhost:8188", Definitions: []model.PipelineInput{testDefinition(t, `{"name":"character-image","kind":"image","provider":"comfyui","description":"test","config":{"workflow":{"1":{"class_type":"Test","inputs":{"text":"{{prompt}}"}}}}}`)}})
	application.SetClientToken("client-secret")
	response = performRequest(application, http.MethodPost, "/api/v1/client/heartbeat", nodeBody, "client-secret")
	assertStatus(t, response, http.StatusOK)
	response = performRequest(application, http.MethodGet, "/api/v1/nodes", "", "secret")
	var nodeList struct {
		Items []model.Node `json:"items"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &nodeList); err != nil {
		t.Fatal(err)
	}
	if len(nodeList.Items) != 1 || nodeList.Items[0].ClientID != "client-a" || nodeList.Items[0].Health != model.HealthUnknown {
		t.Fatalf("unexpected nodes: %#v", nodeList.Items)
	}

	response = performRequestWithKey(application, http.MethodPost, "/api/v1/jobs",
		`{"pipeline":"character-image","input":{"prompt":"a mage"},"maxAttempts":1}`, "secret", "same-key")
	assertStatus(t, response, http.StatusAccepted)
	var first model.Job
	if err := json.Unmarshal(response.Body.Bytes(), &first); err != nil {
		t.Fatal(err)
	}
	response = performRequestWithKey(application, http.MethodPost, "/api/v1/jobs",
		`{"pipeline":"character-image","input": { "prompt": "a mage" },"maxAttempts":1}`, "secret", "same-key")
	assertStatus(t, response, http.StatusOK)
	var second model.Job
	if err := json.Unmarshal(response.Body.Bytes(), &second); err != nil {
		t.Fatal(err)
	}
	if second.ID != first.ID {
		t.Fatalf("idempotency created another job: %q != %q", second.ID, first.ID)
	}
	response = performRequestWithKey(application, http.MethodPost, "/api/v1/jobs",
		`{"pipeline":"character-image","input":{"prompt":"different"},"maxAttempts":1}`, "secret", "same-key")
	assertStatus(t, response, http.StatusConflict)

	response = performRequestWithKey(application, http.MethodPost, "/api/v1/jobs",
		`{"pipeline":"character-image","input":{"seed":9007199254740993,"prompt":"large"}}`, "secret", "large-number")
	assertStatus(t, response, http.StatusAccepted)
	var largeFirst model.Job
	if err := json.Unmarshal(response.Body.Bytes(), &largeFirst); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(largeFirst.Input), "9007199254740993") {
		t.Fatalf("large integer lost precision: %s", largeFirst.Input)
	}
	response = performRequestWithKey(application, http.MethodPost, "/api/v1/jobs",
		`{"pipeline":"character-image","input": { "prompt": "large", "seed": 9007199254740993 } }`, "secret", "large-number")
	assertStatus(t, response, http.StatusOK)
	var largeSecond model.Job
	if err := json.Unmarshal(response.Body.Bytes(), &largeSecond); err != nil {
		t.Fatal(err)
	}
	if largeSecond.ID != largeFirst.ID {
		t.Fatalf("JSON key order broke idempotency: %q != %q", largeSecond.ID, largeFirst.ID)
	}
	response = performRequest(application, http.MethodPost, "/api/v1/jobs/"+first.ID+"/cancel", "", "secret")
	assertStatus(t, response, http.StatusOK)
	var cancelled model.Job
	if err := json.Unmarshal(response.Body.Bytes(), &cancelled); err != nil {
		t.Fatal(err)
	}
	if cancelled.Status != model.JobCancelled {
		t.Fatalf("expected cancelled job, got %s", cancelled.Status)
	}
}

func TestInvalidClientPublicationsRejected(t *testing.T) {
	for _, body := range []string{
		`{"name":"voice","provider":"comfyui","kind":"audio","config":{}}`,
		`{"name":"voice","provider":"comfyui","kind":"video","config":{"workflow":{"1":{"class_type":"Test","inputs":{}}}}}`,
		`{"name":"voice","provider":"other","kind":"image","config":{}}`,
	} {
		if _, err := worker.New("a", "a", "token", []worker.Resource{{ID: "comfy", Enabled: true, BaseURL: "http://localhost", Provider: "comfyui", Definitions: []model.PipelineInput{testDefinition(t, body)}}}); err == nil {
			t.Fatal("accepted " + body)
		}
	}
}

func TestRejectsInvalidClientResourcesAndMissingIdempotency(t *testing.T) {
	storage, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer storage.Close()
	application := New(storage, scheduler.New(storage, provider.NewRegistry(comfyui.Definition(comfyui.NewClient())), t.TempDir(), nil), "secret", "", nil)
	application.SetClientToken("client-secret")
	invalidResource := `{"clientId":"client-a","hostId":"host-a","workerUrl":"http://127.0.0.1:9100","gpus":[],"resources":[{"id":"comfyui","provider":"comfyui","baseUrl":"file:///tmp/socket","enabled":true}]}`
	assertStatus(t, performRequest(application, http.MethodPost, "/api/v1/client/heartbeat", invalidResource, "client-secret"), http.StatusBadRequest)
	missingAgent := `{"clientId":"client-a","hostId":"host-a","gpus":[],"resources":[{"id":"comfyui","provider":"comfyui","capacity":1,"capability":{"id":"comfyui","label":"ComfyUI","target":"host","kinds":["image","audio","3d"],"discovery":false,"fileUpload":true},"binding":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","enabled":true}]}`
	assertStatus(t, performRequest(application, http.MethodPost, "/api/v1/client/heartbeat", missingAgent, "client-secret"), http.StatusBadRequest)
	agentWithPath := `{"clientId":"client-a","hostId":"host-a","workerUrl":"http://127.0.0.1:9100/mahoujin","gpus":[],"resources":[{"id":"comfyui","provider":"comfyui","capacity":1,"capability":{"id":"comfyui","label":"ComfyUI","target":"host","kinds":["image","audio","3d"],"discovery":false,"fileUpload":true},"binding":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","enabled":true}]}`
	assertStatus(t, performRequest(application, http.MethodPost, "/api/v1/client/heartbeat", agentWithPath, "client-secret"), http.StatusBadRequest)
	duplicate := `{"clientId":"client-a","hostId":"host-a","workerUrl":"http://127.0.0.1:9100","gpus":[],"resources":[{"id":"comfyui","provider":"comfyui","capacity":1,"capability":{"id":"comfyui","label":"ComfyUI","target":"host","kinds":["image","audio","3d"],"discovery":false,"fileUpload":true},"binding":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","enabled":true},{"id":"comfyui","provider":"comfyui","capacity":1,"capability":{"id":"comfyui","label":"ComfyUI","target":"host","kinds":["image","audio","3d"],"discovery":false,"fileUpload":true},"binding":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","enabled":true}]}`
	assertStatus(t, performRequest(application, http.MethodPost, "/api/v1/client/heartbeat", duplicate, "client-secret"), http.StatusBadRequest)
	response := performRequest(application, http.MethodPost, "/api/v1/jobs", `{}`, "secret")
	assertStatus(t, response, http.StatusBadRequest)
}

func performRequest(handler http.Handler, method, path, body, token string) *httptest.ResponseRecorder {
	return performRequestWithKey(handler, method, path, body, token, "")
}

func performRequestWithKey(handler http.Handler, method, path, body, token, key string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, bytes.NewBufferString(body))
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	if key != "" {
		request.Header.Set("Idempotency-Key", key)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func assertStatus(t *testing.T, response *httptest.ResponseRecorder, expected int) {
	t.Helper()
	if response.Code != expected {
		t.Fatalf("expected HTTP %d, got %d: %s", expected, response.Code, response.Body.String())
	}
}
