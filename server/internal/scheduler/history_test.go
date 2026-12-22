package scheduler

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mahoujin/server/internal/jobfiles"
	"mahoujin/server/internal/model"
	"mahoujin/server/internal/provider"
	"mahoujin/server/internal/store"
)

func TestDeleteJobRemovesFilesAndRetainsSharedInputs(t *testing.T) {
	dataDir := t.TempDir()
	storage, err := store.Open(filepath.Join(dataDir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer storage.Close()
	ctx := context.Background()
	now := time.Now()
	if err := storage.CreatePipeline(ctx, model.Pipeline{Name: "image", Kind: model.PipelineKindImage, Provider: model.ProviderComfyUI, Config: []byte(`{}`)}); err != nil {
		t.Fatal(err)
	}
	shared, err := jobfiles.Save(dataDir, "shared_input", "shared.png", "image/png", []byte("shared"))
	if err != nil {
		t.Fatal(err)
	}
	orphaned, err := jobfiles.Save(dataDir, "orphaned_input", "orphaned.png", "image/png", []byte("orphaned"))
	if err != nil {
		t.Fatal(err)
	}
	createJob := func(id string, input string) model.Job {
		t.Helper()
		job := model.Job{ID: id, IdempotencyKey: id, Pipeline: "image", Kind: model.PipelineKindImage,
			Provider: model.ProviderComfyUI, Input: []byte(input), Status: model.JobQueued,
			MaxAttempts: 1, CreatedAt: now, UpdatedAt: now}
		if _, _, err := storage.CreateJob(ctx, job); err != nil {
			t.Fatal(err)
		}
		return job
	}
	old := createJob("job-old", `{"image":"file:shared_input","other":"file:orphaned_input"}`)
	createJob("job-keep", `{"image":"file:shared_input"}`)
	if err := storage.FinishJob(ctx, old.ID, model.JobSucceeded, ""); err != nil {
		t.Fatal(err)
	}
	jobDir := filepath.Join(dataDir, "jobs", old.ID)
	if err := os.MkdirAll(jobDir, 0o750); err != nil {
		t.Fatal(err)
	}
	artifactPath := filepath.Join(jobDir, "artifact-test.png")
	if err := os.WriteFile(artifactPath, []byte("image-data"), 0o640); err != nil {
		t.Fatal(err)
	}
	artifact := model.Artifact{ID: "artifact-test", JobID: old.ID, Name: "out.png", MediaType: "image/png", Size: 10, CreatedAt: now}
	if err := storage.CreateArtifact(ctx, artifact, artifactPath); err != nil {
		t.Fatal(err)
	}

	jobs := New(storage, provider.NewRegistry(), dataDir, nil)
	result, err := jobs.DeleteJob(ctx, old.ID)
	if err != nil {
		t.Fatal(err)
	}
	if result.Jobs != 1 || result.Artifacts != 1 || result.InputFiles != 1 || result.ReclaimedBytes != int64(len("image-data")+len("orphaned")) {
		t.Fatalf("CleanupResult = %#v", result)
	}
	if _, err := storage.GetJob(ctx, old.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("deleted job = %v", err)
	}
	if _, err := os.Stat(jobDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("job directory still exists: %v", err)
	}
	if !jobfiles.Exists(dataDir, shared.ID) {
		t.Fatal("shared input was deleted")
	}
	if jobfiles.Exists(dataDir, orphaned.ID) {
		t.Fatal("orphaned input was retained")
	}
	if _, err := jobs.DeleteJob(ctx, "job-keep"); !errors.Is(err, store.ErrJobActive) {
		t.Fatalf("active job deletion error = %v", err)
	}
	if !jobfiles.Exists(dataDir, shared.ID) {
		t.Fatal("active job rejection touched its shared input")
	}
}

func TestPruneJobsDeletesOnlyTerminalCandidates(t *testing.T) {
	dataDir := t.TempDir()
	storage, err := store.Open(filepath.Join(dataDir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer storage.Close()
	ctx := context.Background()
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
	if err := storage.FinishJob(ctx, "terminal", model.JobCancelled, ""); err != nil {
		t.Fatal(err)
	}
	jobs := New(storage, provider.NewRegistry(), dataDir, nil)
	result, err := jobs.PruneJobs(ctx, time.Now().Add(time.Hour), 100)
	if err != nil || result.Jobs != 1 {
		t.Fatalf("PruneJobs() = %#v, %v", result, err)
	}
	if _, err := storage.GetJob(ctx, "queued"); err != nil {
		t.Fatalf("queued job was removed: %v", err)
	}
}

func TestRecoverHistoryCleanupUsesDatabaseCommitState(t *testing.T) {
	for _, committed := range []bool{false, true} {
		name := "uncommitted restores files"
		if committed {
			name = "committed discards files"
		}
		t.Run(name, func(t *testing.T) {
			dataDir := t.TempDir()
			storage, err := store.Open(filepath.Join(dataDir, "test.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer storage.Close()
			ctx := context.Background()
			if err := storage.CreatePipeline(ctx, model.Pipeline{Name: "image", Kind: model.PipelineKindImage, Provider: model.ProviderComfyUI, Config: []byte(`{}`)}); err != nil {
				t.Fatal(err)
			}
			job := model.Job{ID: "job-recovery", IdempotencyKey: "job-recovery", Pipeline: "image", Kind: model.PipelineKindImage,
				Provider: model.ProviderComfyUI, Input: []byte(`{"image":"file:input_recovery"}`), Status: model.JobQueued,
				MaxAttempts: 1, CreatedAt: time.Now(), UpdatedAt: time.Now()}
			if _, _, err := storage.CreateJob(ctx, job); err != nil {
				t.Fatal(err)
			}
			if err := storage.FinishJob(ctx, job.ID, model.JobSucceeded, ""); err != nil {
				t.Fatal(err)
			}
			jobDir := filepath.Join(dataDir, "jobs", job.ID)
			if err := os.MkdirAll(jobDir, 0o750); err != nil {
				t.Fatal(err)
			}
			artifactPath := filepath.Join(jobDir, "out.png")
			if err := os.WriteFile(artifactPath, []byte("image"), 0o640); err != nil {
				t.Fatal(err)
			}
			if _, err := jobfiles.Save(dataDir, "input_recovery", "input.png", "image/png", []byte("input")); err != nil {
				t.Fatal(err)
			}

			batchDir := filepath.Join(dataDir, ".cleanup", "history-recovery")
			if err := os.MkdirAll(batchDir, 0o700); err != nil {
				t.Fatal(err)
			}
			manifest := cleanupManifest{Jobs: []string{job.ID}, Files: []string{
				filepath.Join("jobs", job.ID),
				filepath.Join("job-files", "input_recovery"),
				filepath.Join("job-files", "input_recovery.json"),
			}}
			if err := writeCleanupManifest(batchDir, manifest); err != nil {
				t.Fatal(err)
			}
			originals := []string{jobDir, jobfiles.Path(dataDir, "input_recovery"), jobfiles.Path(dataDir, "input_recovery") + ".json"}
			for index, original := range originals {
				if err := os.Rename(original, filepath.Join(batchDir, fmt.Sprintf("file-%06d", index))); err != nil {
					t.Fatal(err)
				}
			}
			if committed {
				if err := storage.DeleteJobs(ctx, []string{job.ID}); err != nil {
					t.Fatal(err)
				}
			}
			jobs := New(storage, provider.NewRegistry(), dataDir, nil)
			if err := jobs.RecoverHistoryCleanup(ctx); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(batchDir); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("recovery batch still exists: %v", err)
			}
			if committed {
				if _, err := os.Stat(artifactPath); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("committed artifact was restored: %v", err)
				}
				if jobfiles.Exists(dataDir, "input_recovery") {
					t.Fatal("committed input was restored")
				}
				return
			}
			content, err := os.ReadFile(artifactPath)
			if err != nil || string(content) != "image" {
				t.Fatalf("restored artifact = %q, %v", content, err)
			}
			if !jobfiles.Exists(dataDir, "input_recovery") {
				t.Fatal("uncommitted input was not restored")
			}
		})
	}
}
