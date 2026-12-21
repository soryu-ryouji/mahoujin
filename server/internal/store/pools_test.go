package store

import (
	"path/filepath"
	"testing"
	"time"

	"mahoujin/server/internal/model"
)

func TestPoolUnconfirmedAndRecovery(t *testing.T) {
	ctx := t.Context()
	s, err := Open(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	beat := model.ClientHeartbeat{ClientID: "client", HostID: "host", Resources: []model.ClientResource{{ID: "test", Provider: "http-job", Capability: model.Capability{Target: "slots", Kinds: []model.PipelineKind{"audio"}}, Binding: "first", Capacity: 2, Pipelines: []string{"sfx"}, Enabled: true}}}
	nodes, err := s.SyncClientResources(ctx, beat, "http://client", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	n := nodes[0]
	if err := s.UpdateNodeHealth(ctx, n.ID, n.Provider, n.BaseURL, n.Binding, model.HealthOnline, "", time.Now()); err != nil {
		t.Fatal(err)
	}
	p := model.Pipeline{Name: "sfx", Provider: n.Provider, Kind: "audio", Config: []byte(`{"model":"v1"}`)}
	for _, id := range []string{"a", "b", "c"} {
		if _, _, err := s.Enqueue(ctx, model.Job{ID: id, Pipeline: p.Name, Provider: p.Provider, Kind: p.Kind, IdempotencyKey: id, Status: model.JobQueued, Input: []byte("{}")}, p); err != nil {
			t.Fatal(err)
		}
	}
	claim := func(id string, want bool) {
		t.Helper()
		ok, err := s.ClaimJob(ctx, id, n, "sfx", time.Now())
		if err != nil || ok != want {
			t.Fatalf("claim %s=%v: %v", id, ok, err)
		}
	}
	claim("a", true)
	if err := s.HoldSlot(ctx, "a", model.JobCancelled, "unknown"); err != nil {
		t.Fatal(err)
	}
	beat.Resources[0].Binding = "replacement"
	if _, err = s.SyncClientResources(ctx, beat, "http://other", time.Now()); err != nil {
		t.Fatal(err)
	}
	pinned, err := s.GetNode(ctx, n.ID)
	if err != nil || pinned.Binding != "first" || pinned.Enabled || pinned.InUse != 1 {
		t.Fatalf("lost unresolved slot: %+v", pinned)
	}
	beat.Resources[0].Binding = "first"
	if _, err = s.SyncClientResources(ctx, beat, "http://client", time.Now()); err != nil {
		t.Fatal(err)
	}
	if err = s.UpdateNodeHealth(ctx, n.ID, n.Provider, n.BaseURL, n.Binding, model.HealthOnline, "", time.Now()); err != nil {
		t.Fatal(err)
	}
	claim("b", true)
	if err := s.FailOrphanedSubmissions(ctx); err != nil {
		t.Fatal(err)
	}
	claim("c", false)
	got, err := s.GetNode(ctx, n.ID)
	if err != nil || got.InUse != 2 || got.Blocked {
		t.Fatalf("unexpected slot state: %+v %v", got, err)
	}
	if err := s.ReleaseSlot(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	claim("c", true)
	if err := s.ReleaseSlot(ctx, "c"); err == nil {
		t.Fatal("released running task")
	}
}

func TestOneClientHostAndIndependentSlots(t *testing.T) {
	ctx := t.Context()
	db, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	resource := func(id string, target string, capacity int) model.ClientResource {
		return model.ClientResource{ID: id, Provider: "custom", Capacity: capacity, Enabled: true, Pipelines: []string{"sound"}, Binding: id, Capability: model.Capability{Target: target, Kinds: []model.PipelineKind{"audio"}}}
	}
	nodes, err := db.SyncClientResources(ctx, model.ClientHeartbeat{ClientID: "runner", HostID: "gpu", Resources: []model.ClientResource{
		resource("gpu1", "host", 1), resource("gpu2", "host", 1), resource("gateway", "slots", 2),
	}}, "http://localhost:9100", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range nodes {
		if err := db.UpdateNodeHealth(ctx, n.ID, n.Provider, n.BaseURL, n.Binding, model.HealthOnline, "", time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	p := model.Pipeline{Name: "sound", Provider: "custom", Kind: "audio", Config: []byte("{}")}
	claim := func(id string, index int, want bool) {
		t.Helper()
		job := model.Job{ID: id, IdempotencyKey: id, Pipeline: p.Name, Kind: p.Kind, Provider: p.Provider, Status: model.JobQueued, Input: []byte("{}")}
		if _, _, err := db.Enqueue(ctx, job, p); err != nil {
			t.Fatal(err)
		}
		if ok, err := db.ClaimJob(ctx, id, nodes[index], p.Name, time.Now()); err != nil || ok != want {
			t.Fatalf("claim %s got %t / %v", id, ok, err)
		}
	}
	claim("on-gpu", 0, true)
	claim("same-host", 1, false)
	claim("cloud-a", 2, true)
	claim("cloud-b", 2, true)
	claim("cloud-c", 2, false)
}
