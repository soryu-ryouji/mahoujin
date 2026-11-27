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

	"mahoujin/server/internal/model"
	"mahoujin/server/internal/provider"
	"mahoujin/server/internal/provider/comfyui"
	"mahoujin/server/internal/scheduler"
	"mahoujin/server/internal/store"
)

func TestAuthenticationCRUDAndIdempotentJobs(t *testing.T) {
	storage, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer storage.Close()
	providers := provider.NewRegistry(comfyui.NewClient(), provider.YuE2{})
	jobs := scheduler.New(storage, providers, t.TempDir(), slog.New(slog.NewTextHandler(io.Discard, nil)))
	application := New(storage, jobs, "secret", "", slog.New(slog.NewTextHandler(io.Discard, nil)))

	response := performRequest(application, http.MethodGet, "/api/v1/health", "", "")
	assertStatus(t, response, http.StatusOK)
	response = performRequest(application, http.MethodGet, "/api/v1/summary", "", "")
	assertStatus(t, response, http.StatusUnauthorized)

	pipelineBody := `{"name":"character-image","kind":"image","provider":"comfyui","description":"test","config":{"workflow":{"1":{"class_type":"Test","inputs":{"text":"{{prompt}}"}}}}}`
	response = performRequest(application, http.MethodPost, "/api/v1/pipelines", pipelineBody, "secret")
	assertStatus(t, response, http.StatusCreated)
	updatePipeline := `{"kind":"image","provider":"comfyui","description":"updated","config":{"workflow":{"1":{"class_type":"Test","inputs":{"text":"{{prompt}}"}}}}}`
	response = performRequest(application, http.MethodPut, "/api/v1/pipelines/character-image", updatePipeline, "secret")
	assertStatus(t, response, http.StatusOK)
	nodeBody := `{"name":"PC A / ComfyUI","provider":"comfyui","baseUrl":"http://127.0.0.1:8188","hostId":"pc-a","pipelines":["character-image"],"enabled":true}`
	response = performRequest(application, http.MethodPost, "/api/v1/nodes", nodeBody, "secret")
	assertStatus(t, response, http.StatusCreated)
	var node model.Node
	if err := json.Unmarshal(response.Body.Bytes(), &node); err != nil {
		t.Fatal(err)
	}
	if node.Health != model.HealthUnknown || !node.Enabled {
		t.Fatalf("unexpected node: %#v", node)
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
	response = performRequest(application, http.MethodDelete, "/api/v1/pipelines/character-image", "", "secret")
	assertStatus(t, response, http.StatusConflict)
}

func TestRejectsInvalidNodeAndMissingIdempotency(t *testing.T) {
	storage, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer storage.Close()
	application := New(storage, scheduler.New(storage, provider.NewRegistry(comfyui.NewClient(), provider.YuE2{}), t.TempDir(), nil), "secret", "", nil)
	response := performRequest(application, http.MethodPost, "/api/v1/nodes",
		`{"name":"bad","provider":"comfyui","baseUrl":"file:///tmp/socket","hostId":"host","pipelines":[],"enabled":true}`, "secret")
	assertStatus(t, response, http.StatusBadRequest)
	response = performRequest(application, http.MethodPost, "/api/v1/jobs", `{}`, "secret")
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
