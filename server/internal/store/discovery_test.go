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

func TestSyncDiscoveredPipelinesRejectsChangedNodeWithoutPartialWrites(t *testing.T) {
	storage, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer storage.Close()
	now := time.Now()
	node := model.Node{
		ID: "node-a", Name: "PC A", Provider: model.ProviderComfyUI, BaseURL: "http://127.0.0.1:8188",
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
	input := PipelineSyncInput{
		BaseName: "comfyui-test", AlternateName: "comfyui-test-alternate", Description: "test",
		Config: json.RawMessage(`{"workflow":{"1":{"class_type":"Test","inputs":{}}}`),
		Source: model.PipelineSource{Provider: model.ProviderComfyUI, NodeID: node.ID, Path: "workflows/test.json"},
	}
	if _, err := storage.SyncDiscoveredPipelines(context.Background(), node, []PipelineSyncInput{input}); !errors.Is(err, ErrNodeChanged) {
		t.Fatalf("SyncDiscoveredPipelines() error = %v, want ErrNodeChanged", err)
	}
	if _, err := storage.GetPipeline(context.Background(), "comfyui-test"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("pipeline created after node change: %v", err)
	}
}
