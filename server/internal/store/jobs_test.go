package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"mahoujin/server/internal/model"
)

func TestClaimJobEnforcesPhysicalHostExclusion(t *testing.T) {
	storage, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer storage.Close()
	ctx := context.Background()
	now := time.Now()
	pipeline := model.Pipeline{Name: "image", Kind: model.PipelineKindImage, Provider: model.ProviderComfyUI,
		Config: []byte(`{"workflow":{"1":{}}}`), CreatedAt: now, UpdatedAt: now}
	if err := storage.CreatePipeline(ctx, pipeline); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"node-a", "node-b", "node-c"} {
		host := "host-a"
		if id == "node-c" {
			host = "host-b"
		}
		if err := storage.CreateNode(ctx, model.Node{ID: id, Name: id, Provider: model.ProviderComfyUI,
			BaseURL: "http://127.0.0.1", HostID: host, Pipelines: []string{"image"}, Enabled: true,
			Health: model.HealthOnline, CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"job-a", "job-b", "job-c"} {
		if _, _, err := storage.CreateJob(ctx, model.Job{ID: id, IdempotencyKey: id, Pipeline: "image",
			Kind: model.PipelineKindImage, Provider: model.ProviderComfyUI, Input: []byte(`{}`),
			Status: model.JobQueued, MaxAttempts: 1, CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	nodeA, _ := storage.GetNode(ctx, "node-a")
	claimed, err := storage.ClaimJob(ctx, "job-a", nodeA, "image", now)
	if err != nil || !claimed {
		t.Fatalf("first claim: claimed=%v err=%v", claimed, err)
	}
	nodeB, _ := storage.GetNode(ctx, "node-b")
	claimed, err = storage.ClaimJob(ctx, "job-b", nodeB, "image", now)
	if err != nil || claimed {
		t.Fatalf("same-host claim must fail: claimed=%v err=%v", claimed, err)
	}
	nodeC, _ := storage.GetNode(ctx, "node-c")
	claimed, err = storage.ClaimJob(ctx, "job-c", nodeC, "image", now)
	if err != nil || !claimed {
		t.Fatalf("other-host claim: claimed=%v err=%v", claimed, err)
	}
	if err := storage.FinishJob(ctx, "job-a", model.JobSucceeded, ""); err != nil {
		t.Fatal(err)
	}
	nodeB, _ = storage.GetNode(ctx, "node-b")
	claimed, err = storage.ClaimJob(ctx, "job-b", nodeB, "image", now)
	if err != nil || !claimed {
		t.Fatalf("claim after completion: claimed=%v err=%v", claimed, err)
	}
}

func TestHostBlockPersistsAcrossNewNodesAndClaim(t *testing.T) {
	storage, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer storage.Close()
	ctx := context.Background()
	now := time.Now()
	node := model.Node{ID: "old-node", Name: "old", Provider: model.ProviderComfyUI, BaseURL: "http://127.0.0.1:8188",
		HostID: "host-a", Pipelines: []string{}, Enabled: true, Health: model.HealthOnline, CreatedAt: now, UpdatedAt: now}
	if err := storage.CreateNode(ctx, node); err != nil {
		t.Fatal(err)
	}
	if err := storage.BlockHost(ctx, "host-a", "job-a", "uncertain"); err != nil {
		t.Fatal(err)
	}
	newNode := model.Node{ID: "new-node", Name: "new", Provider: model.ProviderComfyUI, BaseURL: "http://127.0.0.1:8189",
		HostID: "host-a", Pipelines: []string{"image"}, Enabled: true, Health: model.HealthOnline, CreatedAt: now, UpdatedAt: now}
	if err := storage.CreateNode(ctx, newNode); err != nil {
		t.Fatal(err)
	}
	newNode, err = storage.GetNode(ctx, newNode.ID)
	if err != nil || !newNode.Blocked {
		t.Fatalf("new node must inherit persistent host block: %#v %v", newNode, err)
	}
	if err := storage.CreatePipeline(t.Context(), model.Pipeline{Name: "image", Kind: model.PipelineKindImage, Provider: model.ProviderComfyUI, Config: []byte(`{}`)}); err != nil {
		t.Fatal(err)
	}
	job := model.Job{ID: "job-blocked", IdempotencyKey: "job-blocked", Pipeline: "image", Kind: model.PipelineKindImage,
		Provider: model.ProviderComfyUI, Input: []byte(`{}`), Status: model.JobQueued, MaxAttempts: 1, CreatedAt: now, UpdatedAt: now}
	if _, _, err := storage.CreateJob(ctx, job); err != nil {
		t.Fatal(err)
	}
	claimed, err := storage.ClaimJob(ctx, job.ID, newNode, "image", now)
	if err != nil || claimed {
		t.Fatalf("blocked host claim: claimed=%v err=%v", claimed, err)
	}
	if err := storage.UnblockHost(ctx, "host-a"); err != nil {
		t.Fatal(err)
	}
	newNode, _ = storage.GetNode(ctx, newNode.ID)
	newNode.Health = model.HealthOnline // Unblock intentionally requires a fresh probe.
	if err := storage.UpdateNodeHealth(ctx, newNode.ID, newNode.Provider, newNode.BaseURL, newNode.Binding, model.HealthOnline, "", now); err != nil {
		t.Fatal(err)
	}
	newNode, _ = storage.GetNode(ctx, newNode.ID)
	claimed, err = storage.ClaimJob(ctx, job.ID, newNode, "image", now)
	if err != nil || !claimed {
		t.Fatalf("unblocked host claim: claimed=%v err=%v", claimed, err)
	}
	if err := storage.CancelQueued(ctx, job.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("queued cancellation must not finish a claimed job: %v", err)
	}
	running, _ := storage.GetJob(ctx, job.ID)
	if running.Status != model.JobRunning {
		t.Fatalf("claimed job changed status: %#v", running)
	}
	newNode.Name = "must not mutate while running"
	if err := storage.UpdateNode(ctx, newNode); !errors.Is(err, ErrNodeBusy) {
		t.Fatalf("expected atomic node busy error, got %v", err)
	}
}

func TestHealthProbeCannotOverwriteChangedEndpoint(t *testing.T) {
	storage, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer storage.Close()
	ctx := context.Background()
	now := time.Now()
	node := model.Node{ID: "node", Name: "node", Provider: model.ProviderComfyUI, BaseURL: "http://old.local",
		HostID: "host", Pipelines: []string{}, Enabled: true, Health: model.HealthOnline, CreatedAt: now, UpdatedAt: now}
	if err := storage.CreateNode(ctx, node); err != nil {
		t.Fatal(err)
	}
	node.BaseURL = "http://new.local"
	node.Health = model.HealthUnknown
	node.UpdatedAt = now.Add(time.Second)
	if err := storage.UpdateNode(ctx, node); err != nil {
		t.Fatal(err)
	}
	if err := storage.UpdateNodeHealth(ctx, node.ID, node.Provider, "http://old.local", "", model.HealthOnline, "stale", now); err != nil {
		t.Fatal(err)
	}
	updated, err := storage.GetNode(ctx, node.ID)
	if err != nil || updated.Health != model.HealthUnknown || updated.StatusMessage != "" {
		t.Fatalf("stale probe overwrote new endpoint: %#v %v", updated, err)
	}
}

func TestCreateJobIsIdempotent(t *testing.T) {
	storage, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer storage.Close()
	ctx := context.Background()
	if err := storage.CreatePipeline(t.Context(), model.Pipeline{Name: "image", Kind: model.PipelineKindImage, Provider: model.ProviderComfyUI, Config: []byte(`{}`)}); err != nil {
		t.Fatal(err)
	}
	job := model.Job{ID: "job-1", IdempotencyKey: "same-key", Pipeline: "image", Kind: model.PipelineKindImage,
		Provider: model.ProviderComfyUI, Input: []byte(`{}`), Status: model.JobQueued, MaxAttempts: 1,
		CreatedAt: time.Now(), UpdatedAt: time.Now()}
	_, created, err := storage.CreateJob(ctx, job)
	if err != nil || !created {
		t.Fatalf("first create: created=%v err=%v", created, err)
	}
	job.ID = "job-2"
	existing, created, err := storage.CreateJob(ctx, job)
	if err != nil || created || existing.ID != "job-1" {
		t.Fatalf("second create: created=%v existing=%q err=%v", created, existing.ID, err)
	}
}
