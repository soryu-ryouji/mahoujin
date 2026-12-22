package api

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"mahoujin/contracts/bundle"
	"mahoujin/server/internal/model"
	"mahoujin/server/internal/provider"
	"mahoujin/server/internal/scheduler"
	"mahoujin/server/internal/store"
)

func TestDeleteClientRequiresOfflineState(t *testing.T) {
	storage, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer storage.Close()
	application := New(storage, scheduler.New(storage, provider.NewRegistry(), t.TempDir(), nil), "secret", "", nil)
	application.monitor.record(model.ClientHeartbeat{ClientID: "online", HostID: "host"}, time.Now(), "")
	application.monitor.record(model.ClientHeartbeat{ClientID: "offline", HostID: "host"}, time.Now().Add(-time.Minute), "")
	if err := storage.SaveDeployment(t.Context(), bundle.Deployment{Request: bundle.Request{Target: "persisted"}}); err != nil {
		t.Fatal(err)
	}

	assertStatus(t, performRequest(application, http.MethodDelete, "/api/v1/clients/online", "", "secret"), http.StatusConflict)
	assertStatus(t, performRequest(application, http.MethodDelete, "/api/v1/clients/offline", "", ""), http.StatusUnauthorized)
	assertStatus(t, performRequest(application, http.MethodDelete, "/api/v1/clients/offline", "", "secret"), http.StatusNoContent)
	assertStatus(t, performRequest(application, http.MethodDelete, "/api/v1/clients/offline", "", "secret"), http.StatusNotFound)
	assertStatus(t, performRequest(application, http.MethodDelete, "/api/v1/clients/persisted", "", "secret"), http.StatusNoContent)
}

func TestDeleteAndPruneJobEndpoints(t *testing.T) {
	dataDir := t.TempDir()
	storage, err := store.Open(filepath.Join(dataDir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer storage.Close()
	ctx := t.Context()
	if err := storage.CreatePipeline(ctx, model.Pipeline{Name: "image", Kind: model.PipelineKindImage, Provider: model.ProviderComfyUI, Config: []byte(`{}`)}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"terminal", "queued"} {
		if _, _, err := storage.CreateJob(ctx, model.Job{ID: id, IdempotencyKey: id, Pipeline: "image", Kind: model.PipelineKindImage,
			Provider: model.ProviderComfyUI, Input: []byte(`{}`), Status: model.JobQueued, MaxAttempts: 1,
			CreatedAt: time.Now(), UpdatedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	if err := storage.FinishJob(ctx, "terminal", model.JobSucceeded, ""); err != nil {
		t.Fatal(err)
	}
	application := New(storage, scheduler.New(storage, provider.NewRegistry(), dataDir, nil), "secret", "", nil)
	assertStatus(t, performRequest(application, http.MethodDelete, "/api/v1/jobs/queued", "", "secret"), http.StatusConflict)
	assertStatus(t, performRequest(application, http.MethodPost, "/api/v1/jobs/prune", `{"olderThanDays":0}`, "secret"), http.StatusBadRequest)
	response := performRequest(application, http.MethodPost, "/api/v1/jobs/prune", `{"olderThanDays":30}`, "secret")
	assertStatus(t, response, http.StatusOK)
	var result scheduler.CleanupResult
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil || result.Jobs != 0 {
		t.Fatalf("prune result = %#v, %v", result, err)
	}
	assertStatus(t, performRequest(application, http.MethodDelete, "/api/v1/jobs/terminal", "", "secret"), http.StatusNoContent)
	assertStatus(t, performRequest(application, http.MethodGet, "/api/v1/jobs/terminal", "", "secret"), http.StatusNotFound)
}
