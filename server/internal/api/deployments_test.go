package api

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mahoujin/contracts/bundle"
	"mahoujin/server/internal/model"
	"mahoujin/server/internal/provider"
	"mahoujin/server/internal/scheduler"
	"mahoujin/server/internal/store"
)

func TestDeploymentControl(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	app := New(db, scheduler.New(db, provider.NewRemoteRegistry("worker", db), t.TempDir(), nil), "admin", "", nil)
	app.SetClientToken("worker")
	sample, err := os.ReadFile("../../../contracts/client-heartbeat.v1.example.json")
	if err != nil {
		t.Fatal(err)
	}
	var src, dst model.ClientHeartbeat
	for _, h := range []*model.ClientHeartbeat{&src, &dst} {
		if err = json.Unmarshal(sample, h); err != nil {
			t.Fatal(err)
		}
		h.Sync = &bundle.Inventory{Resource: h.Resources[0].ID}
	}
	dst.ClientID = "client-b"
	dst.HostID = "host-b"
	dst.WorkerURL = "http://192.168.1.12:9100"
	dst.Resources[0].Publications = nil
	pub := src.Resources[0].Publications[0]
	m := bundle.Manifest{Name: "bundle", Version: "1", Pipelines: []bundle.File{{Path: pub.Name, Size: 128, SHA256: pub.Digest}}, Signature: strings.Repeat("a", 64)}
	m.Revision = m.ID()
	src.Sync.Offers = []bundle.Manifest{m}
	beat := func(h model.ClientHeartbeat) *bundle.Control {
		t.Helper()
		raw, _ := json.Marshal(h)
		resp := performRequest(app, "POST", "/api/v1/client/heartbeat", string(raw), "worker")
		assertStatus(t, resp, 200)
		var out struct {
			Sync *bundle.Control `json:"sync"`
		}
		if err := json.Unmarshal(resp.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out.Sync
	}
	create := func(auth string, status int) bundle.Deployment {
		t.Helper()
		data, _ := json.Marshal(bundle.Request{Source: src.ClientID, Target: dst.ClientID, Bundles: []string{m.Revision}})
		resp := performRequest(app, "POST", "/api/v1/deployments", string(data), auth)
		assertStatus(t, resp, status)
		var d bundle.Deployment
		_ = json.Unmarshal(resp.Body.Bytes(), &d)
		return d
	}
	beat(src)
	beat(dst)
	create("worker", 401)
	create("admin", 400)
	dst.Sync.AcceptFrom = []string{"offline", src.ClientID}
	beat(dst)
	auto, _ := json.Marshal(bundle.Request{Target: dst.ClientID, Bundles: []string{m.Revision}})
	resp := performRequest(app, "POST", "/api/v1/deployments", string(auto), "admin")
	assertStatus(t, resp, 202)
	var d bundle.Deployment
	if err := json.Unmarshal(resp.Body.Bytes(), &d); err != nil || d.Source != src.ClientID {
		t.Fatal("auto source selection failed", err)
	}
	create("admin", 409)
	pull := beat(dst).Pull
	grants := beat(src).Grants
	if pull == nil || pull.ID != d.ID || pull.Endpoint != src.WorkerURL || len(grants) != 1 || grants[0].Token != pull.Token || pull.Token == "" {
		t.Fatal("incorrect transfer grant")
	}
	if strings.Contains(performRequest(app, "GET", "/api/v1/clients", "", "admin").Body.String(), pull.Token) {
		t.Fatal("grant leaked")
	}
	cancel := "/api/v1/deployments/" + d.ID + "/cancel"
	assertStatus(t, performRequest(app, "POST", cancel, "", "admin"), 200)
	if beat(dst).Pull != nil || len(beat(src).Grants) > 0 {
		t.Fatal("cancel did not revoke grants")
	}
	d = create("admin", 202)
	// Simulate the source and target reconnecting to a restarted Server.
	app = New(db, scheduler.New(db, provider.NewRemoteRegistry("worker", db), t.TempDir(), nil), "admin", "", nil)
	app.SetClientToken("worker")
	if beat(dst).Pull != nil {
		t.Fatal("plan resumed before source returned")
	}
	beat(src)
	if got := beat(dst).Pull; got == nil || got.ID != d.ID || got.Token == pull.Token {
		t.Fatal("plan not restored or stale ticket")
	}
	ctx := t.Context()
	if err := db.BlockHost(ctx, dst.HostID, "in-flight", "unknown"); err != nil {
		t.Fatal(err)
	}
	dst.Sync.Status = &bundle.Status{ID: d.ID, State: "draining"}
	if beat(dst).Activate != "" {
		t.Fatal("attempted to switch a blocked host")
	}
	if err := db.UnblockHost(ctx, dst.HostID); err != nil {
		t.Fatal(err)
	}
	if got := beat(dst); got.Activate != d.ID {
		t.Fatalf("no drain permission: %+v", got)
	}
	n, err := db.GetNode(t.Context(), store.NodeID(dst.ClientID, dst.Sync.Resource))
	if err != nil || n.Enabled {
		t.Fatal("not paused", err)
	}
	assertStatus(t, performRequest(app, "POST", "/api/v1/deployments/"+d.ID+"/cancel", "", "admin"), 409)
	dst.Sync.Status.State = "complete"
	dst.Sync.Installed = []string{m.Revision}
	dst.Resources[0].Publications = src.Resources[0].Publications
	if beat(dst).Pull != nil || len(beat(src).Grants) > 0 {
		t.Fatal("completed deployment still active")
	}
	plans, err := db.Deployments(t.Context())
	if err != nil || plans[dst.ClientID].State != "complete" {
		t.Fatal(plans, err)
	}
	n, err = db.GetNode(ctx, n.ID)
	if err != nil || !n.Enabled {
		t.Fatal("target not re-enabled", err)
	}
	if err = db.UpdateNodeHealth(ctx, n.ID, n.Provider, n.BaseURL, n.Binding, model.HealthOnline, "ok", time.Now()); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"current", "next"} {
		if _, _, err = db.CreateJob(ctx, model.Job{ID: id, IdempotencyKey: id, Pipeline: pub.Name, Provider: n.Provider, Kind: "image", Input: []byte("{}"), Status: model.JobQueued}); err != nil {
			t.Fatal(err)
		}
	}
	if claimed, err := db.ClaimJob(ctx, "current", n, pub.Name, time.Now()); err != nil || !claimed {
		t.Fatal(err)
	}
	d = create("admin", 202)
	dst.Sync.Status = &bundle.Status{ID: d.ID, State: "draining"}
	if beat(dst).Activate != "" {
		t.Fatal("activated with an in-flight job")
	}
	if err = db.FinishJob(ctx, "current", model.JobSucceeded, ""); err != nil {
		t.Fatal(err)
	}
	if claimed, err := db.ClaimJob(ctx, "next", n, pub.Name, time.Now()); err != nil || claimed {
		t.Fatal("new job claimed during drain", err)
	}
	if beat(dst).Activate != d.ID {
		t.Fatal("target did not resume after completing the old job")
	}
}
