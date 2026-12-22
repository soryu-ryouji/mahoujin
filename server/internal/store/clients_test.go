package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"mahoujin/contracts/bundle"
	"mahoujin/server/internal/model"
)

func TestDeleteClientRemovesProjectionAndProtectsRunningJobs(t *testing.T) {
	storage, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer storage.Close()
	ctx := context.Background()
	now := time.Now()
	node := model.Node{ID: "node-client", ClientID: "client-old", ResourceID: "gpu", Name: "GPU",
		Provider: model.ProviderComfyUI, BaseURL: "http://127.0.0.1:9100", HostID: "host-old",
		Pipelines: []string{"image"}, Enabled: true, Health: model.HealthOnline, CreatedAt: now, UpdatedAt: now}
	if err := storage.CreateNode(ctx, node); err != nil {
		t.Fatal(err)
	}
	if err := storage.CreatePipeline(ctx, model.Pipeline{Name: "image", Kind: model.PipelineKindImage, Provider: model.ProviderComfyUI, Config: []byte(`{}`)}); err != nil {
		t.Fatal(err)
	}
	if _, err := storage.db.ExecContext(ctx, `INSERT INTO pipeline_routes(client_id,resource_id,name,digest,revision) VALUES(?,?,?,?,?)`,
		"client-old", "gpu", "image", "digest", "revision"); err != nil {
		t.Fatal(err)
	}
	if err := storage.SaveDeployment(ctx, bundle.Deployment{Request: bundle.Request{Target: "client-old"}}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := storage.CreateJob(ctx, model.Job{ID: "job-running", IdempotencyKey: "job-running", Pipeline: "image",
		Kind: model.PipelineKindImage, Provider: model.ProviderComfyUI, Input: []byte(`{}`), Status: model.JobQueued,
		MaxAttempts: 1, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	claimed, err := storage.ClaimJob(ctx, "job-running", node, "image", now)
	if err != nil || !claimed {
		t.Fatalf("ClaimJob() = %v, %v", claimed, err)
	}
	if err := storage.DeleteClient(ctx, "client-old"); !errors.Is(err, ErrClientBusy) {
		t.Fatalf("DeleteClient() running error = %v", err)
	}
	if err := storage.FinishJob(ctx, "job-running", model.JobSucceeded, ""); err != nil {
		t.Fatal(err)
	}
	if err := storage.DeleteClient(ctx, "client-old"); err != nil {
		t.Fatal(err)
	}
	if _, err := storage.GetNode(ctx, node.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("node still exists: %v", err)
	}
	deployment, err := storage.Deployment(ctx, "client-old")
	if err != nil || deployment.Target != "" {
		t.Fatalf("deployment = %#v, %v", deployment, err)
	}
	var routes int
	if err := storage.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM pipeline_routes WHERE client_id='client-old'`).Scan(&routes); err != nil || routes != 0 {
		t.Fatalf("routes = %d, %v", routes, err)
	}
	if _, err := storage.GetJob(ctx, "job-running"); err != nil {
		t.Fatalf("historical job must be retained: %v", err)
	}
}
