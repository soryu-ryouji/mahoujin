package store

import (
	"context"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"mahoujin/server/internal/model"
)

func TestAutoPipelinesBecomeEffectiveAndClearWhenDisabled(t *testing.T) {
	storage, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer storage.Close()
	ctx := context.Background()
	now := time.Now()
	discoveredAt := now.Add(-time.Minute)
	node := model.Node{
		ID: NodeID("client-a", "comfyui"), Name: "PC A", Provider: model.ProviderComfyUI,
		BaseURL: "http://127.0.0.1:8188", HostID: "host-a",
		ClientID: "client-a", ResourceID: "comfyui", WorkerURL: "http://127.0.0.1:9100",
		ManualPipelines: []string{"manual"}, DiscoveredPipelines: []string{"auto", "manual"},
		AutoPipelines: true, LastDiscoveredAt: &discoveredAt, Enabled: true, Health: model.HealthOnline,
		CreatedAt: now, UpdatedAt: now,
	}
	if err := storage.CreateNode(ctx, node); err != nil {
		t.Fatal(err)
	}
	created, err := storage.GetNode(ctx, node.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(created.Pipelines, []string{"manual", "auto"}) ||
		!slices.Equal(created.ManualPipelines, []string{"manual"}) ||
		!slices.Equal(created.DiscoveredPipelines, []string{"auto", "manual"}) {
		t.Fatalf("effective pipelines = %#v", created)
	}

	if err := storage.CreatePipeline(t.Context(), model.Pipeline{Name: "auto", Kind: model.PipelineKindImage, Provider: model.ProviderComfyUI, Config: []byte(`{}`)}); err != nil {
		t.Fatal(err)
	}
	job := model.Job{ID: "job-auto", IdempotencyKey: "job-auto", Pipeline: "auto",
		Kind: model.PipelineKindImage, Provider: model.ProviderComfyUI, Input: []byte(`{}`),
		Status: model.JobQueued, MaxAttempts: 1, CreatedAt: now, UpdatedAt: now}
	if _, _, err := storage.CreateJob(ctx, job); err != nil {
		t.Fatal(err)
	}
	if claimed, err := storage.ClaimJob(ctx, job.ID, created, "auto", now); err != nil || !claimed {
		t.Fatalf("auto pipeline claim = %v, %v", claimed, err)
	}
	if err := storage.FinishJob(ctx, job.ID, model.JobSucceeded, ""); err != nil {
		t.Fatal(err)
	}

	// A heartbeat that opts out of auto discovery keeps manual pipelines only.
	heartbeat := model.ClientHeartbeat{ClientID: "client-a", HostID: "host-a", Resources: []model.ClientResource{{Capability: model.Capability{Target: "host", Kinds: []model.PipelineKind{"image"}}, Capacity: 1, Binding: "v1",
		ID: "comfyui", Name: "PC A", Provider: model.ProviderComfyUI,
		Pipelines: []string{"manual"}, AutoPipelines: false, Enabled: true,
	}}}
	if _, err := storage.SyncClientResources(ctx, heartbeat, "http://127.0.0.1:9100", now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	updated, err := storage.GetNode(ctx, node.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.AutoPipelines || !slices.Equal(updated.Pipelines, []string{"manual"}) ||
		len(updated.DiscoveredPipelines) != 0 || updated.LastDiscoveredAt != nil {
		t.Fatalf("opt-out did not clear discovered pipelines: %#v", updated)
	}
}
