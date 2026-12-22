package store

import (
	"context"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"mahoujin/server/internal/model"
)

func TestRestartRequiresConfirmedRoutes(t *testing.T) {
	ctx := context.Background()
	db, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Now()
	def := model.PipelineInput{Name: "image", Provider: "comfyui", Kind: "image", Description: "central", Config: []byte(`{"workflow":{}}`)}
	pub, err := def.Publication()
	if err != nil {
		t.Fatal(err)
	}
	h := model.ClientHeartbeat{ClientID: "A", HostID: "host", WorkerURL: "http://localhost:9000", Resources: []model.ClientResource{{ID: "gpu", Provider: def.Provider, Capability: model.Capability{Target: "host"}, Enabled: true, Publications: []model.Publication{pub}}}}
	nodes, _, err := db.ApplyHeartbeat(ctx, &h, now)
	if err != nil || len(nodes) != 1 || !slices.Equal(nodes[0].Pipelines, []string{"image"}) {
		t.Fatal(nodes, err)
	}
	job, _, err := db.CreateJob(ctx, model.Job{ID: "job", IdempotencyKey: "job", Pipeline: def.Name, Provider: def.Provider, Kind: def.Kind, Status: model.JobQueued, CreatedAt: now, UpdatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	if err = db.BlockHost(ctx, "host", "job", "test"); err != nil {
		t.Fatal(err)
	}
	if err = db.ResetClientRoutes(ctx); err != nil {
		t.Fatal(err)
	}
	node, err := db.GetNode(ctx, nodes[0].ID)
	if err != nil || node.Enabled || node.LastHeartbeatAt != nil || len(node.Pipelines) != 0 || !node.Blocked {
		t.Fatal(node, err)
	}
	if _, err = db.GetPipeline(ctx, def.Name); err != ErrNotFound {
		t.Fatal("stale pipeline available", err)
	}
	if snapshot, err := db.GetRevision(ctx, job.PipelineRevision); err != nil || snapshot.Name != def.Name {
		t.Fatal("job lost its immutable snapshot", err)
	}
}
