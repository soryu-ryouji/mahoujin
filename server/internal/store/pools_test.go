package store

import (
	"path/filepath"
	"testing"
	"time"

	"mahoujin/server/internal/model"
)

func poolPublication(t *testing.T, name string, provider model.Provider, config string) model.Publication {
	t.Helper()
	p := model.PipelineInput{Name: name, Provider: provider, Kind: "audio", Description: "test", Config: []byte(config)}
	pub, err := p.Publication()
	if err != nil {
		t.Fatal(err)
	}
	return pub
}

func TestPoolUnconfirmedAndRecovery(t *testing.T) {
	ctx := t.Context()
	s, err := Open(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	beat := model.ClientHeartbeat{ClientID: "client", HostID: "host", Resources: []model.ClientResource{{ID: "test", Provider: "http-job", Capability: model.Capability{Target: "slots", Kinds: []model.PipelineKind{"audio"}}, Binding: "first", Capacity: 2, Publications: []model.Publication{poolPublication(t, "sfx", "http-job", `{"model":"v1"}`)}, Enabled: true}}}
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
	beat.Resources[0].Enabled = false
	if _, err = s.SyncClientResources(ctx, beat, "http://client", time.Now()); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.CanRestartClient(ctx, beat.ClientID, beat.HostID); err != nil || ok {
		t.Fatal("an unresolved slot must block restart", err)
	}
	beat.Resources[0].Enabled = true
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
		return model.ClientResource{ID: id, Provider: "custom", Capacity: capacity, Enabled: true, Publications: []model.Publication{poolPublication(t, "sound", "custom", "{}")}, Binding: id, Capability: model.Capability{Target: target, Kinds: []model.PipelineKind{"audio"}}}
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

func TestClientUpdatesSharedFileOnAllResourcesTogether(t *testing.T) {
	ctx := t.Context()
	db, err := Open(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	apply := func(version string) []model.Node {
		t.Helper()
		pub := poolPublication(t, "voice", "http-job", `{"model":"`+version+`"}`)
		h := model.ClientHeartbeat{ClientID: "a", WorkerURL: "http://localhost", Resources: []model.ClientResource{}}
		for _, id := range []string{"first", "second"} {
			h.Resources = append(h.Resources, model.ClientResource{ID: id, Binding: id, Provider: "http-job", Enabled: true,
				Capability: model.Capability{Target: "slots", Kinds: []model.PipelineKind{"audio"}}, Publications: []model.Publication{pub}})
		}
		nodes, warnings, err := db.ApplyHeartbeat(ctx, &h, time.Now())
		if err != nil || len(warnings) > 0 || len(nodes) != 2 {
			t.Fatalf("apply %s: %v, %v", version, warnings, err)
		}
		return nodes
	}
	apply("one")
	previous := poolPublication(t, "voice", "http-job", `{"model":"one"}`)
	other := poolPublication(t, "voice", "http-job", `{"model":"two"}`)
	h := model.ClientHeartbeat{ClientID: "a", WorkerURL: "http://localhost", Resources: []model.ClientResource{
		{ID: "first", Provider: "http-job", Capability: model.Capability{Target: "slots"}, Publications: []model.Publication{other}},
		{ID: "second", Provider: "http-job", Capability: model.Capability{Target: "slots"}, Publications: []model.Publication{previous}},
	}}
	nodes, warnings, err := db.ApplyHeartbeat(ctx, &h, time.Now())
	if err != nil || len(warnings) != 1 || len(nodes) != 2 || len(nodes[0].Pipelines) != 0 || len(nodes[1].Pipelines) != 1 {
		t.Fatalf("conflict affected matching publisher: %v %v %v", nodes, warnings, err)
	}
	p, err := db.GetPipeline(ctx, "voice")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = db.Enqueue(ctx, model.Job{ID: "old", Pipeline: p.Name, Provider: p.Provider, Kind: p.Kind, Status: model.JobQueued, Input: []byte("{}")}, p); err != nil {
		t.Fatal(err)
	}
	for _, n := range apply("two") {
		if len(n.Pipelines) != 1 || n.Pipelines[0] != "voice" {
			t.Fatal(n.Pipelines)
		}
		if err := db.UpdateNodeHealth(ctx, n.ID, n.Provider, n.BaseURL, n.Binding, model.HealthOnline, "", time.Now()); err != nil {
			t.Fatal(err)
		}
		if claimed, err := db.ClaimJob(ctx, "old", n, p.Name, time.Now()); err != nil || claimed {
			t.Fatalf("old job claimed by new version: %v, %v", claimed, err)
		}
	}
}
