package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"mahoujin/server/internal/model"
)

func TestSyncClientResourcesLifecycle(t *testing.T) {
	storage, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer storage.Close()
	ctx := context.Background()
	now := time.Now()
	heartbeat := model.ClientHeartbeat{
		ClientID: "client-a", HostID: "host-a",
		Resources: []model.ClientResource{{Capability: model.Capability{Target: "host", Kinds: []model.PipelineKind{"image"}}, Capacity: 1, Binding: "v1",
			ID: "comfyui", Name: "PC A / ComfyUI", Provider: model.ProviderComfyUI,
			Pipelines: []string{"image"}, Enabled: true,
		}},
	}
	nodes, err := storage.SyncClientResources(ctx, heartbeat, "http://192.168.1.11:9100", now)
	if err != nil || len(nodes) != 1 {
		t.Fatalf("SyncClientResources() = %#v, %v", nodes, err)
	}
	node := nodes[0]
	if node.ID != NodeID("client-a", "comfyui") {
		t.Fatalf("node ID = %q", node.ID)
	}
	if node.BaseURL != "http://192.168.1.11:9100/worker/v1/resources/comfyui" {
		t.Fatalf("node routing = %#v", node)
	}
	if node.Health != model.HealthUnknown || node.Enabled != true || node.LastHeartbeatAt == nil {
		t.Fatalf("new node = %#v", node)
	}
	if err := storage.UpdateNodeHealth(ctx, node.ID, node.Provider, node.BaseURL, node.Binding, model.HealthOnline, "ok", now); err != nil {
		t.Fatal(err)
	}

	// A heartbeat that only changes scheduling metadata preserves probe state.
	heartbeat.Resources[0].Pipelines = []string{"image", "image-hires"}
	heartbeat.Resources[0].Enabled = false
	nodes, err = storage.SyncClientResources(ctx, heartbeat, "http://192.168.1.11:9100", now.Add(5*time.Second))
	if err != nil || len(nodes) != 1 {
		t.Fatalf("second sync = %#v, %v", nodes, err)
	}
	if nodes[0].Health != model.HealthOnline || nodes[0].Enabled || len(nodes[0].Pipelines) != 2 {
		t.Fatalf("second sync node = %#v", nodes[0])
	}

	// Dropping a resource from the heartbeat removes the node.
	nodes, err = storage.SyncClientResources(ctx, model.ClientHeartbeat{ClientID: "client-a", HostID: "host-a"},
		"http://192.168.1.11:9100", now.Add(10*time.Second))
	if err != nil || len(nodes) != 0 {
		t.Fatalf("sync without resources = %#v, %v", nodes, err)
	}
	if _, err := storage.GetNode(ctx, node.ID); err == nil {
		t.Fatal("node was not removed")
	}
}

func TestSyncClientResourcesKeepsBusyNodeUntilJobEnds(t *testing.T) {
	storage, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer storage.Close()
	ctx := context.Background()
	now := time.Now()
	definition := model.PipelineInput{Name: "image", Kind: "image", Provider: "comfyui", Config: []byte(`{}`), Description: "test"}
	pub, err := definition.Publication()
	if err != nil {
		t.Fatal(err)
	}
	heartbeat := model.ClientHeartbeat{ClientID: "client-a", HostID: "host-a",
		Resources: []model.ClientResource{{Capability: model.Capability{Target: "host", Kinds: []model.PipelineKind{"image"}}, Capacity: 1, Binding: "v1", ID: "comfyui", Name: "ComfyUI", Provider: model.ProviderComfyUI,
			Publications: []model.Publication{pub}, Enabled: true}}}
	nodes, err := storage.SyncClientResources(ctx, heartbeat, "http://127.0.0.1:9100", now)
	if err != nil || len(nodes) != 1 {
		t.Fatalf("initial sync = %#v, %v", nodes, err)
	}
	node := nodes[0]
	if err := storage.UpdateNodeHealth(ctx, node.ID, node.Provider, node.BaseURL, node.Binding, model.HealthOnline, "ok", now); err != nil {
		t.Fatal(err)
	}
	node.Health = model.HealthOnline
	if _, _, err := storage.CreateJob(ctx, model.Job{ID: "job-a", IdempotencyKey: "job-a", Pipeline: "image",
		Kind: model.PipelineKindImage, Provider: model.ProviderComfyUI, Input: []byte(`{}`), Status: model.JobQueued,
		MaxAttempts: 1, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if claimed, err := storage.ClaimJob(ctx, "job-a", node, "image", now); err != nil || !claimed {
		t.Fatalf("ClaimJob() = %v, %v", claimed, err)
	}

	if _, err := storage.SyncClientResources(ctx, model.ClientHeartbeat{ClientID: "client-a", HostID: "host-a"},
		"http://127.0.0.1:9100", now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	kept, err := storage.GetNode(ctx, node.ID)
	if err != nil {
		t.Fatal(err)
	}
	if kept.Enabled || kept.Health != model.HealthOffline || kept.StatusMessage == "" {
		t.Fatalf("busy node was not disabled: %#v", kept)
	}
	if _, err := storage.RemoveStaleClientNodes(ctx, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := storage.GetNode(ctx, node.ID); err != nil {
		t.Fatalf("busy node was removed while a job runs: %v", err)
	}
	if err := storage.FinishJob(ctx, "job-a", model.JobSucceeded, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := storage.RemoveStaleClientNodes(ctx, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := storage.GetNode(ctx, node.ID); err != ErrNotFound {
		t.Fatalf("finished node was not swept: %v", err)
	}
}

func TestRemoveStaleClientNodesKeepsFreshHeartbeat(t *testing.T) {
	storage, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer storage.Close()
	ctx := context.Background()
	now := time.Now()
	for _, client := range []string{"fresh", "stale"} {
		receivedAt := now.Add(-time.Minute)
		if client == "fresh" {
			receivedAt = now
		}
		if _, err := storage.SyncClientResources(ctx, model.ClientHeartbeat{ClientID: client, HostID: client,
			Resources: []model.ClientResource{{Capability: model.Capability{Target: "host", Kinds: []model.PipelineKind{"image"}}, Capacity: 1, Binding: "v1", ID: "comfyui", Name: client, Provider: model.ProviderComfyUI,
				Pipelines: []string{"image"}, Enabled: true}}}, "http://127.0.0.1:9100", receivedAt); err != nil {
			t.Fatal(err)
		}
	}
	removed, err := storage.RemoveStaleClientNodes(ctx, now.Add(-30*time.Second))
	if err != nil || removed != 1 {
		t.Fatalf("RemoveStaleClientNodes() = %d, %v", removed, err)
	}
	nodes, err := storage.ListNodes(ctx)
	if err != nil || len(nodes) != 1 || nodes[0].ClientID != "fresh" {
		t.Fatalf("remaining nodes = %#v, %v", nodes, err)
	}
}

func TestReopenKeepsRegisteredNodes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")
	storage, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if err := storage.CreateNode(context.Background(), model.Node{ID: "node-current", ClientID: "pc", Name: "ComfyUI",
		Provider: model.ProviderComfyUI, BaseURL: "http://127.0.0.1:8188", HostID: "host-a", Enabled: true,
		Health: model.HealthOnline, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := storage.Close(); err != nil {
		t.Fatal(err)
	}
	storage, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer storage.Close()
	if _, err := storage.GetNode(context.Background(), "node-current"); err != nil {
		t.Fatalf("node missing after reopen: %v", err)
	}
}

// SyncClientResources upserts every resource reported by a heartbeat and
// removes resources the client no longer reports. A node with a running job is
// kept but disabled until the job finishes and the next sweep removes it.
func (s *Store) SyncClientResources(ctx context.Context, heartbeat model.ClientHeartbeat, workerURL string, now time.Time) ([]model.Node, error) {
	heartbeat.Resources = append([]model.ClientResource(nil), heartbeat.Resources...)
	heartbeat.WorkerURL = workerURL
	nodes, _, err := s.ApplyHeartbeat(ctx, &heartbeat, now)
	return nodes, err
}
