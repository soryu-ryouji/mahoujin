package store

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"mahoujin/server/internal/model"
)

func TestArtifactCleanupRechecksHeldSlotsAndRollsBackBatch(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(filepath.Join(dir, "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := t.Context()
	p := model.Pipeline{Name: "demo", Kind: "image", Provider: model.ProviderComfyUI, Config: []byte(`{}`)}
	ids := []string{"first", "second"}
	for _, id := range ids {
		job := model.Job{ID: id, IdempotencyKey: id, Pipeline: p.Name, Kind: p.Kind, Provider: p.Provider, Status: model.JobFailed, Input: []byte(`{}`)}
		if _, _, err := s.Enqueue(ctx, job, p); err != nil {
			t.Fatal(err)
		}
		if err := s.CreateArtifact(ctx, model.Artifact{ID: id, JobID: id, Name: "result", CreatedAt: time.Now()}, filepath.Join(dir, id)); err != nil {
			t.Fatal(err)
		}
	}
	items, err := s.ArtifactCleanups(ctx, ids)
	if err != nil || len(items) != 2 {
		t.Fatal(items, err)
	}
	// Make the second row ineligible after the scheduler staged both files.
	if _, err := s.db.ExecContext(ctx, "UPDATE jobs SET slot_held=1 WHERE id=?", items[1].JobID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ArtifactCleanups(ctx, ids); !errors.Is(err, ErrJobSlotHeld) {
		t.Fatal("did not reject a held slot", err)
	}
	if err := s.DeleteArtifacts(ctx, items); err == nil {
		t.Fatal("committed an ineligible batch")
	}
	for _, id := range ids {
		if _, err := s.GetArtifact(ctx, id); err != nil {
			t.Fatalf("partial batch deletion: %v", err)
		}
	}
}
