package api

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"mahoujin/server/internal/model"
	"mahoujin/server/internal/provider"
	"mahoujin/server/internal/provider/comfyui"
	"mahoujin/server/internal/scheduler"
	"mahoujin/server/internal/store"
)

func newWaitTestAPI(t *testing.T) (*API, *store.Store, model.Job) {
	t.Helper()
	storage, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { storage.Close() })
	now := time.Now()
	if err := storage.CreatePipeline(t.Context(), model.Pipeline{
		Name: "image", Kind: model.PipelineKindImage, Provider: model.ProviderComfyUI,
		Config:    json.RawMessage(`{"workflow":{"1":{"class_type":"Test","inputs":{}}}}`),
		CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	job, _, err := storage.CreateJob(t.Context(), model.Job{
		ID: "job-wait", IdempotencyKey: "wait-key", Pipeline: "image", Kind: model.PipelineKindImage,
		Provider: model.ProviderComfyUI, Input: json.RawMessage(`{}`), Status: model.JobQueued,
		MaxAttempts: 1, CreatedAt: now, UpdatedAt: now,
	})
	if err != nil {
		t.Fatal(err)
	}
	providers := provider.NewRegistry(comfyui.NewClient(), provider.YuE2{})
	application := New(storage, scheduler.New(storage, providers, t.TempDir(), slog.New(slog.DiscardHandler)),
		"secret", "", slog.New(slog.DiscardHandler))
	return application, storage, job
}

func TestGetJobWaitsForTimeoutWhileQueued(t *testing.T) {
	application, _, job := newWaitTestAPI(t)
	started := time.Now()
	response := performRequest(application, http.MethodGet, "/api/v1/jobs/"+job.ID+"?wait=1", "", "secret")
	elapsed := time.Since(started)
	assertStatus(t, response, http.StatusOK)
	var returned model.Job
	if err := json.Unmarshal(response.Body.Bytes(), &returned); err != nil {
		t.Fatal(err)
	}
	if returned.Status != model.JobQueued {
		t.Fatalf("status = %q", returned.Status)
	}
	if elapsed < 900*time.Millisecond || elapsed > 5*time.Second {
		t.Fatalf("wait elapsed = %v", elapsed)
	}
}

func TestGetJobReturnsImmediatelyWhenTerminal(t *testing.T) {
	application, storage, job := newWaitTestAPI(t)
	if err := storage.FinishJob(t.Context(), job.ID, model.JobSucceeded, ""); err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	response := performRequest(application, http.MethodGet, "/api/v1/jobs/"+job.ID+"?wait=30", "", "secret")
	elapsed := time.Since(started)
	assertStatus(t, response, http.StatusOK)
	if elapsed > time.Second {
		t.Fatalf("terminal job waited %v", elapsed)
	}
	var returned model.Job
	if err := json.Unmarshal(response.Body.Bytes(), &returned); err != nil {
		t.Fatal(err)
	}
	if returned.Status != model.JobSucceeded {
		t.Fatalf("status = %q", returned.Status)
	}
}

func TestGetJobRejectsInvalidWait(t *testing.T) {
	application, _, job := newWaitTestAPI(t)
	response := performRequest(application, http.MethodGet, "/api/v1/jobs/"+job.ID+"?wait=abc", "", "secret")
	assertStatus(t, response, http.StatusBadRequest)
	if body, _ := io.ReadAll(response.Body); len(body) == 0 {
		t.Fatal("expected error body")
	}
}

func TestParseJobWaitClamps(t *testing.T) {
	wait, err := parseJobWait("600")
	if err != nil || wait != maxJobWait {
		t.Fatalf("wait = %v err = %v", wait, err)
	}
	if wait, err := parseJobWait(""); err != nil || wait != 0 {
		t.Fatalf("empty wait = %v err = %v", wait, err)
	}
	if _, err := parseJobWait("-1"); err == nil {
		t.Fatal("negative wait must fail")
	}
}
