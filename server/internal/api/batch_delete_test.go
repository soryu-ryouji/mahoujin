package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mahoujin/server/internal/jobfiles"
	"mahoujin/server/internal/model"
	"mahoujin/server/internal/provider"
	"mahoujin/server/internal/scheduler"
	"mahoujin/server/internal/store"
)

func TestBatchDeleteJobsAndArtifacts(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := t.Context()
	app := New(db, scheduler.New(db, provider.NewRegistry(), dir, nil), "admin", "", nil)
	app.SetClientToken("worker")
	if err := db.CreatePipeline(ctx, model.Pipeline{Name: "image", Kind: "image", Provider: model.ProviderComfyUI, Config: []byte(`{}`)}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"shared", "private"} {
		if _, err := jobfiles.Save(dir, id, "ref.png", "image/png", []byte(id)); err != nil {
			t.Fatal(err)
		}
	}
	paths := map[string]string{}
	for _, id := range []string{"one", "two", "active"} {
		input := `{"image":"file:shared"}`
		if id == "one" {
			input = `{"image":"file:shared","other":"file:private"}`
		}
		job := model.Job{ID: id, IdempotencyKey: id, Pipeline: "image", Kind: "image", Provider: model.ProviderComfyUI, Input: []byte(input), Status: model.JobQueued, CreatedAt: time.Now(), UpdatedAt: time.Now()}
		if _, _, err := db.CreateJob(ctx, job); err != nil {
			t.Fatal(err)
		}
		if id != "active" {
			if err := db.FinishJob(ctx, id, model.JobSucceeded, ""); err != nil {
				t.Fatal(err)
			}
		}
		jobDir := filepath.Join(dir, "jobs", id)
		if err := os.MkdirAll(jobDir, 0700); err != nil {
			t.Fatal(err)
		}
		for _, suffix := range []string{"_a", "_b"} {
			aid := id + suffix
			path := filepath.Join(jobDir, aid+".png")
			paths[aid] = path
			if err := os.WriteFile(path, []byte("data"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := db.CreateArtifact(ctx, model.Artifact{ID: aid, JobID: id, Name: "same.png", MediaType: "image/png", Size: 4, CreatedAt: time.Now()}, path); err != nil {
				t.Fatal(err)
			}
		}
	}
	const files = "/api/v1/artifacts/batch-delete"
	const jobs = "/api/v1/jobs/batch-delete"
	post := func(path, body string, want int) scheduler.CleanupResult {
		t.Helper()
		w := performRequest(app, http.MethodPost, path, body, "admin")
		assertStatus(t, w, want)
		var result scheduler.CleanupResult
		if want == http.StatusOK {
			if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
		}
		return result
	}
	for _, path := range []string{files, jobs} {
		assertStatus(t, performRequest(app, http.MethodPost, path, `{"ids":["one"]}`, "worker"), http.StatusUnauthorized)
		for _, body := range []string{`{}`, `{"ids":[]}`, `{"ids":["one","one"]}`, `{"ids":["../one"]}`, `{"ids":["one"],"all":true}`, `{"ids":[` + strings.Repeat(`"one",`, 500) + `"two"]}`} {
			post(path, body, http.StatusBadRequest)
		}
	}
	post(files, `{"ids":["one_a","missing"]}`, 404)
	post(files, `{"ids":["one_a","active_a"]}`, 409)
	post(jobs, `{"ids":["two","active"]}`, 409)
	post(jobs, `{"ids":["one","missing"]}`, 404)
	for id, path := range paths {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("failed batch touched %s: %v", id, err)
		}
		if _, err := db.GetArtifact(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	result := post(files, `{"ids":["one_a","two_b"]}`, 200)
	if result != (scheduler.CleanupResult{Artifacts: 2, ReclaimedBytes: 8}) {
		t.Fatal(result)
	}
	for id, path := range paths {
		deleted := id == "one_a" || id == "two_b"
		if _, err := os.Stat(path); os.IsNotExist(err) != deleted {
			t.Fatal(id, err)
		}
		if _, err := db.GetArtifact(ctx, id); errors.Is(err, store.ErrNotFound) != deleted {
			t.Fatal(id, err)
		}
	}
	if job, err := db.GetJobByIdempotencyKey(ctx, "", "one"); err != nil || len(job.Artifacts) != 1 || job.Artifacts[0].ID != "one_b" || !jobfiles.Exists(dir, "private") {
		t.Fatal("lost job, input or unselected file", job, err)
	}
	if result = post(jobs, `{"ids":["one","two"]}`, 200); result.Jobs != 2 || result.Artifacts != 2 || result.InputFiles != 1 {
		t.Fatal(result)
	}
	for _, id := range []string{"one", "two"} {
		if _, err := db.GetJob(ctx, id); !errors.Is(err, store.ErrNotFound) {
			t.Fatal(id, err)
		}
		if _, err := os.Stat(filepath.Join(dir, "jobs", id)); !os.IsNotExist(err) {
			t.Fatal(id, err)
		}
	}
	if !jobfiles.Exists(dir, "shared") || jobfiles.Exists(dir, "private") {
		t.Fatal("incorrect input reference cleanup")
	}
	if entries, err := os.ReadDir(filepath.Join(dir, ".cleanup")); err != nil || len(entries) != 0 {
		t.Fatal("staging files left", entries, err)
	}
}
