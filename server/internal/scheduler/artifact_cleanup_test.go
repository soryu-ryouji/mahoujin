package scheduler

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mahoujin/server/internal/model"
	"mahoujin/server/internal/provider"
	"mahoujin/server/internal/store"
)

func TestArtifactCleanupRecovery(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := t.Context()
	s := New(db, provider.NewRegistry(), dir, nil)
	if err := db.CreatePipeline(ctx, model.Pipeline{Name: "demo", Kind: "image", Provider: model.ProviderComfyUI, Config: []byte(`{}`)}); err != nil {
		t.Fatal(err)
	}
	job := model.Job{ID: "job", IdempotencyKey: "job", Pipeline: "demo", Kind: "image", Provider: model.ProviderComfyUI, Status: model.JobQueued, Input: []byte(`{}`), CreatedAt: time.Now(), UpdatedAt: time.Now()}
	if _, _, err := db.CreateJob(ctx, job); err != nil {
		t.Fatal(err)
	}
	if err := db.FinishJob(ctx, job.ID, model.JobSucceeded, ""); err != nil {
		t.Fatal(err)
	}
	rel := filepath.Join("jobs", job.ID, "output.png")
	path := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("content"), 0600); err != nil {
		t.Fatal(err)
	}
	preview := thumbnailPath(path, GridThumbnail)
	if err := os.WriteFile(preview, []byte("preview"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := db.CreateArtifact(ctx, model.Artifact{ID: "output", JobID: job.ID, Name: "example.png", Size: 7, CreatedAt: time.Now()}, path); err != nil {
		t.Fatal(err)
	}
	batch := filepath.Join(dir, ".cleanup", "interrupted")
	manifest := cleanupManifest{Artifacts: []string{"output"}, Files: []string{rel}}
	for _, bad := range []string{filepath.Dir(rel), filepath.Join("job-files", "output.png"), filepath.Join("jobs", job.ID, "other.png"), filepath.Join("..", "output.png")} {
		if _, err := s.cleanupEntries(batch, cleanupManifest{Artifacts: manifest.Artifacts, Files: []string{bad}}); err == nil {
			t.Fatalf("allowed %q", bad)
		}
	}
	// A failed SQLite commit restores the staged original immediately.
	failure := errors.New("simulated failure")
	if _, err := s.commitCleanup(manifest, nil, CleanupResult{}, func() error { return failure }); !errors.Is(err, failure) {
		t.Fatal(err)
	}
	for _, committed := range []bool{false, true} {
		if err := os.MkdirAll(batch, 0700); err != nil {
			t.Fatal(err)
		}
		if err := writeCleanupManifest(batch, manifest); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(path, filepath.Join(batch, "file-000000")); err != nil {
			t.Fatal(err)
		}
		if committed {
			if err := db.DeleteArtifact(ctx, "output"); err != nil {
				t.Fatal(err)
			}
		}
		if err := s.RecoverHistoryCleanup(ctx); err != nil {
			t.Fatal(err)
		}
		if _, err := db.GetJob(ctx, job.ID); err != nil {
			t.Fatal(err)
		}
		if content, err := os.ReadFile(path); os.IsNotExist(err) != committed || !committed && string(content) != "content" {
			t.Fatal(committed, err)
		}
		if content, err := os.ReadFile(preview); os.IsNotExist(err) != committed || !committed && string(content) != "preview" {
			t.Fatal("unexpected preview after recovery", committed, err)
		}
		if _, err := os.Stat(batch); !os.IsNotExist(err) {
			t.Fatal("stale cleanup batch", err)
		}
	}
}
