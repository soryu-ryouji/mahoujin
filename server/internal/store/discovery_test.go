package store

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"mahoujin/server/internal/model"
)

func TestSharedWorkflowRemovedOnlyAfterLastCompleteWithdrawal(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { db.Close() }()
	ctx := t.Context()
	now := time.Now()
	add := func(id string) model.Node {
		n := model.Node{ID: NodeID(id, "gpu"), ClientID: id, ResourceID: "gpu", Provider: "comfyui", Name: id, HostID: id,
			BaseURL: "http://localhost", AutoPipelines: true, Enabled: true, Health: model.HealthOnline, LastHeartbeatAt: &now}
		if err := db.CreateNode(ctx, n); err != nil {
			t.Fatal(err)
		}
		in := &model.NodeDiscovery{WorkflowsComplete: true, Workflows: []model.DiscoveredWorkflow{{Executable: true, Pipeline: "shared", Description: "demo", Kind: "image", Config: json.RawMessage(`{"workflow":{}}`)}}}
		results, err := db.SyncDiscoveredPipelines(ctx, n, in)
		if err != nil || results["imported"]+results["existing"] != 1 {
			t.Fatal(results, err)
		}
		return n
	}
	a := add("a")
	b := add("b")
	if _, err := db.SyncDiscoveredPipelines(ctx, a, &model.NodeDiscovery{WorkflowsComplete: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SyncDiscoveredPipelines(ctx, b, &model.NodeDiscovery{WorkflowsComplete: false}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.RemoveStaleClientNodes(ctx, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.GetPipeline(ctx, "shared"); err != nil {
		t.Fatal("partial discovery or offline removed definition", err)
	}
	if _, err := db.SyncClientResources(ctx, model.ClientHeartbeat{ClientID: "b"}, "", time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := db.GetPipeline(ctx, "shared"); !errors.Is(err, ErrNotFound) {
		t.Fatal("last withdrawal did not retire workflow", err)
	}
}

func TestSyncDiscoveredPipelinesRejectsChangedNodeWithoutPartialWrites(t *testing.T) {
	storage, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer storage.Close()
	now := time.Now()
	node := model.Node{
		ID: "node-a", Name: "PC A", AutoPipelines: true, Provider: model.ProviderComfyUI, BaseURL: "http://127.0.0.1:8188",
		HostID: "host-a", Pipelines: []string{}, Enabled: true, CreatedAt: now, UpdatedAt: now,
	}
	if err := storage.CreateNode(context.Background(), node); err != nil {
		t.Fatal(err)
	}
	changed := node
	changed.BaseURL = "http://127.0.0.1:8189"
	changed.UpdatedAt = now.Add(time.Second)
	if err := storage.UpdateNode(context.Background(), changed); err != nil {
		t.Fatal(err)
	}
	input := &model.NodeDiscovery{Workflows: []model.DiscoveredWorkflow{{Pipeline: "comfyui-test", Executable: true, Kind: "image", Description: "test", Config: json.RawMessage(`{}`)}}}
	if _, err := storage.SyncDiscoveredPipelines(context.Background(), node, input); !errors.Is(err, ErrNodeChanged) {
		t.Fatalf("SyncDiscoveredPipelines() error = %v, want ErrNodeChanged", err)
	}
	if _, err := storage.GetPipeline(context.Background(), "comfyui-test"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("pipeline created after node change: %v", err)
	}
}
