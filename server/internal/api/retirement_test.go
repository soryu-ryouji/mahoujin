package api

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mahoujin/server/internal/model"
	"mahoujin/server/internal/store"
)

func TestRetiredProviderHistoryAndReplay(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	db := filepath.Join(dir, "old.db")
	legacy, err := store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	pipeline := model.Pipeline{Name: "custom-audio", Kind: model.PipelineKindAudio, Provider: model.ProviderYuE2,
		Config: []byte(`{}`), CreatedAt: now, UpdatedAt: now}
	if err := legacy.CreatePipeline(ctx, pipeline); err != nil {
		t.Fatal(err)
	}
	job := model.Job{ID: "old", IdempotencyKey: "original", Pipeline: pipeline.Name, Kind: pipeline.Kind, Provider: pipeline.Provider,
		Input: []byte(`{"duration":10,"seed":42}`), MaxAttempts: 1, Status: model.JobSucceeded, CreatedAt: now, UpdatedAt: now}
	if _, _, err := legacy.CreateJob(ctx, job); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "old.mp3")
	if err := os.WriteFile(path, []byte("ID3-test"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := legacy.CreateArtifact(ctx, model.Artifact{ID: "sound", JobID: job.ID, Name: "old.mp3", Size: 8, MediaType: "audio/mpeg", CreatedAt: now}, path); err != nil {
		t.Fatal(err)
	}
	if err := legacy.BlockHost(ctx, "gpu", job.ID, "unconfirmed"); err != nil {
		t.Fatal(err)
	}
	if err := legacy.Close(); err != nil {
		t.Fatal(err)
	}

	storage, err := store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	defer storage.Close()
	app := New(storage, nil, "secret", "", nil)
	const body = `{"pipeline":"custom-audio","input":{"seed":42,"duration":10}}`
	const create = `{"provider":"yue2","kind":"audio","name":"another","config":{}}`
	for _, request := range []struct{ method, route, body string }{
		{http.MethodPost, "/api/v1/pipelines", create},
		{http.MethodPut, "/api/v1/pipelines/custom-audio", `{"provider":"yue2","kind":"audio","config":{}}`},
		{http.MethodDelete, "/api/v1/pipelines/custom-audio", ""},
		{http.MethodPost, "/api/v1/jobs", body},
	} {
		response := performRequestWithKey(app, request.method, request.route, request.body, "secret", "new")
		assertStatus(t, response, http.StatusConflict)
		if !strings.Contains(response.Body.String(), `"provider_retired"`) {
			t.Fatalf("wrong error: %s", response.Body)
		}
	}
	conflict := performRequestWithKey(app, http.MethodPost, "/api/v1/jobs", strings.Replace(body, "42", "43", 1), "secret", job.IdempotencyKey)
	assertStatus(t, conflict, http.StatusConflict)
	if !strings.Contains(conflict.Body.String(), `"idempotency_conflict"`) {
		t.Fatalf("wrong conflict: %s", conflict.Body)
	}
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		route := "/api/v1/jobs"
		if method == http.MethodGet {
			route += "/old"
		}
		response := performRequestWithKey(app, method, route, body, "secret", job.IdempotencyKey)
		assertStatus(t, response, http.StatusOK)
		var got model.Job
		if err := json.Unmarshal(response.Body.Bytes(), &got); err != nil || got.ID != job.ID || got.Provider != job.Provider || got.Status != job.Status || len(got.Artifacts) != 1 {
			t.Fatalf("history lost: %s err=%v", response.Body, err)
		}
		url := got.Artifacts[0].URL
		assertStatus(t, performRequest(app, http.MethodGet, url, "", ""), http.StatusUnauthorized)
		download := performRequest(app, http.MethodGet, url, "", "secret")
		assertStatus(t, download, http.StatusOK)
		if download.Header().Get("Content-Type") != "audio/mpeg" || download.Body.String() != "ID3-test" {
			t.Fatalf("invalid download: %v %s", download.Header(), download.Body)
		}
	}
	if jobs, err := storage.ListJobs(ctx, "", 10); err != nil || len(jobs) != 1 {
		t.Fatalf("created extra jobs: %v err=%v", jobs, err)
	}
	if blocked, err := storage.HostBlocked(ctx, "gpu"); err != nil || !blocked {
		t.Fatalf("lost host lock: blocked=%v err=%v", blocked, err)
	}
}
