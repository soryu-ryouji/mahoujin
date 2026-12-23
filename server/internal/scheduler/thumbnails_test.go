package scheduler

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"mahoujin/server/internal/model"
	"mahoujin/server/internal/provider"
	"mahoujin/server/internal/store"
)

type imageProvider struct{ controlledProvider }

func (*imageProvider) Download(_ context.Context, _ model.Node, _ provider.RemoteArtifact, w io.Writer) error {
	return png.Encode(w, image.NewGray(image.Rect(0, 0, 640, 320)))
}

func TestWarmThumbnailsAndCleanup(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if err := db.CreatePipeline(ctx, model.Pipeline{Name: "image", Kind: model.PipelineKindImage, Provider: model.ProviderComfyUI, Config: []byte("{}")}); err != nil {
		t.Fatal(err)
	}
	createSafetyJob(t, db, "warm", 1)
	s := New(db, provider.NewRegistry(), dir, nil)
	remote := provider.RemoteArtifact{Name: "test.png", MediaType: "image/png", Reference: "image"}
	if err := s.saveArtifact(ctx, &imageProvider{}, model.Node{}, "warm", remote, ""); err != nil {
		t.Fatal(err)
	}
	files, err := db.ListStoredArtifacts(ctx, "warm")
	if err != nil || len(files) != 1 {
		t.Fatalf("saved artifacts: %v, %v", files, err)
	}
	item := files[0]
	s.workers.Add(1)
	go s.warmThumbnails(ctx)
	defer func() { cancel(); s.workers.Wait() }()
	deadline := time.Now().Add(3 * time.Second)
	for _, size := range thumbnailSizes {
		for {
			if _, ok := s.cachedThumbnail(item, size); ok {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("no background preview for %d", size)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	// A new scheduler can serve both sizes without rebuilding the cache.
	fresh := New(db, provider.NewRegistry(), dir, nil)
	for _, size := range thumbnailSizes {
		if _, ok := fresh.cachedThumbnail(item, size); !ok {
			t.Fatal("disk cache missed after restart")
		}
	}
	if err := db.FinishJob(ctx, "warm", model.JobSucceeded, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DeleteJob(ctx, "warm"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Thumbnail(ctx, item, GridThumbnail); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stale warm-up after cleanup: %v", err)
	}
	if _, err := os.Stat(filepath.Dir(item.StoragePath)); !os.IsNotExist(err) {
		t.Fatal("deleted job directory was re-created")
	}
}

func TestConcurrentThumbnailMiss(t *testing.T) {
	dir := t.TempDir()
	s := New(nil, nil, dir, nil)
	jobDir := filepath.Join(dir, "jobs", "job")
	if err := os.MkdirAll(jobDir, 0700); err != nil {
		t.Fatal(err)
	}
	item := store.StoredArtifact{
		Artifact:    model.Artifact{ID: "pic", JobID: "job", MediaType: "image/png"},
		StoragePath: filepath.Join(jobDir, "pic.png"),
	}
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewGray(image.Rect(0, 0, 640, 320))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(item.StoragePath, data.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := s.Thumbnail(cancelled, item, ListThumbnail); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled caller: %v", err)
	}
	var wg sync.WaitGroup
	for i := range 12 {
		wg.Add(1)
		go func(size int) {
			defer wg.Done()
			img, err := s.Thumbnail(t.Context(), item, size)
			if err != nil {
				t.Error(err)
				return
			}
			cfg, _, err := image.DecodeConfig(bytes.NewReader(img.Data))
			if err != nil || cfg.Width != size || cfg.Height != size/2 {
				t.Errorf("unexpected thumbnail %v, %v", cfg, err)
			}
		}(thumbnailSizes[i%2])
	}
	wg.Wait()
	if files, err := os.ReadDir(jobDir); err != nil || len(files) != 3 {
		t.Fatalf("expected original and two previews, got %v, %v", files, err)
	}
	if err := os.Remove(item.StoragePath); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Thumbnail(t.Context(), item, ListThumbnail); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("served preview with missing original", err)
	}
}
