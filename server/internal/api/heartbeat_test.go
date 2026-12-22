package api

import (
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"mahoujin/contracts/bundle"
	"mahoujin/server/internal/catalog"
	"mahoujin/server/internal/model"
	"mahoujin/server/internal/provider"
	"mahoujin/server/internal/scheduler"
	"mahoujin/server/internal/store"
)

func TestClientAuthority(t *testing.T) {
	dir := t.TempDir()
	assets := filepath.Join(dir, "assets", "comfyui")
	if err := os.MkdirAll(assets, 0700); err != nil {
		t.Fatal(err)
	}
	cfg := `[runtime.comfyui]
id='server-gpu'
port=8855
allow_file_upload=false
kinds=['image']
`
	for _, name := range []string{"first", "second"} {
		body := `{"name":"` + name + `","description":"central","kind":"image","provider":"comfyui","config":{"workflow":{"1":{"class_type":"test","inputs":{}}}}}`
		if err := os.WriteFile(filepath.Join(assets, name+".json"), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		cfg += "[[runtime.comfyui.pipelines]]\nname='" + name + "'\nversion='1'\nfile='" + name + ".json'\n"
	}
	path := filepath.Join(dir, "runtime.toml")
	if err := os.WriteFile(path, []byte(cfg), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := catalog.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	c.Run(t.Context(), slog.New(slog.DiscardHandler))
	packs := c.Snapshot().Offers
	first, second := packs[0].Revision, packs[1].Revision
	db, err := store.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	start := func() *API {
		t.Helper()
		if err := db.ResetClientRoutes(t.Context()); err != nil {
			t.Fatal(err)
		}
		a := New(db, scheduler.New(db, provider.NewRemoteRegistry("worker", db), dir, nil), "admin", "", nil)
		a.SetClientToken("worker")
		a.SetCatalog(c)
		return a
	}
	a := start()
	assertStatus(t, performRequest(a, "POST", "/api/v1/client/heartbeat", `{}`, "worker"), 400)
	assertStatus(t, performRequest(a, "POST", "/api/v1/nodes/test/discover", `{}`, "admin"), 404)
	h := model.ClientHeartbeat{ClientID: "A", HostID: "gpu", Hello: strings.Repeat("a", 64), WorkerURL: "http://127.0.0.1:9100"}
	type response struct {
		Bootstrap *bundle.Bootstrap
		Sync      *bundle.Control
	}
	beat := func(status int) response {
		t.Helper()
		h.Proof = bundle.ReportProof(h.ClientID, h.HostID, h.WorkerURL, h.Hello, h.Sync)
		raw, _ := json.Marshal(h)
		res := performRequest(a, "POST", bundle.HeartbeatPath, string(raw), "worker")
		assertStatus(t, res, status)
		var ack response
		if err := json.Unmarshal(res.Body.Bytes(), &ack); err != nil {
			t.Fatal(err)
		}
		if ack.Sync != nil && !ack.Sync.Verify(h.ClientID, h.Hello) {
			t.Fatal("invalid control proof")
		}
		return ack
	}
	for _, body := range []string{
		`{"clientId":"A","hostId":"gpu","resources":[{"id":"local","autoPipelines":true}]}`,
		`{"clientId":"A","hostId":"gpu","sync":{"offers":[]}}`,
		`{"clientId":"A","hostId":"gpu","sync":{"pipelines":["local"]}}`,
	} {
		assertStatus(t, performRequest(a, "POST", bundle.HeartbeatPath, body, "worker"), 400)
	}
	boot := beat(200).Bootstrap
	if boot == nil || !boot.Verify("A", h.Hello) || boot.Profile.Port != 8855 || boot.Profile.AllowUpload || len(boot.Assigned) != 0 {
		t.Fatal(boot)
	}
	inv := &bundle.Inventory{ProfileID: boot.Profile.Digest(), Resource: boot.Profile.ID, Binding: strings.Repeat("b", 64), Ready: true}
	h.Sync = inv
	// The preceding bootstrap proof did not cover this inventory.
	raw, _ := json.Marshal(h)
	assertStatus(t, performRequest(a, "POST", bundle.HeartbeatPath, string(raw), "worker"), 400)
	beat(200)
	check := func(names ...string) {
		t.Helper()
		n, err := db.GetNode(t.Context(), store.NodeID("A", "server-gpu"))
		if err != nil || n.Capability.FileUpload || n.Enabled != (len(names) > 0) || !slices.Equal(n.Pipelines, names) {
			t.Fatal(n, err, names)
		}
	}
	inv.Installed = []string{second}
	if beat(200).Sync.Pull != nil {
		t.Fatal("unsolicited deployment")
	}
	check()
	assign := func(replace bool, ids []string) bundle.Deployment {
		t.Helper()
		raw, _ := json.Marshal(bundle.Request{Target: "A", Bundles: ids, Replace: replace})
		res := performRequest(a, "POST", "/api/v1/deployments", string(raw), "admin")
		assertStatus(t, res, 202)
		var d bundle.Deployment
		if err := json.Unmarshal(res.Body.Bytes(), &d); err != nil {
			t.Fatal(err)
		}
		return d
	}
	assertStatus(t, performRequest(a, "POST", "/api/v1/deployments", `{"source":"peer","target":"A","bundles":["`+first+`"]}`, "admin"), 400)
	for _, body := range []string{`{"target":"A","replace":true}`, `{"target":"A","replace":true,"bundles":null}`, `{"target":"A","bundles":[]}`} {
		assertStatus(t, performRequest(a, "POST", "/api/v1/deployments", body, "admin"), 400)
	}
	apply := func(d bundle.Deployment) {
		t.Helper()
		ctl := beat(200).Sync
		if ctl.Pull == nil || ctl.Pull.Clear != (len(d.Bundles) == 0) || len(ctl.Pull.Manifests) != len(d.Bundles) {
			t.Fatal(ctl)
		}
		inv.Status = &bundle.Status{ID: d.ID, State: "draining"}
		if beat(200).Sync.Activate != d.ID {
			t.Fatal("missing activation grant")
		}
		inv.Installed = d.Bundles
		inv.Status.State = "complete"
		beat(200)
		inv.Status = nil
		plans, err := db.Deployments(t.Context())
		if err != nil || plans["A"].State != "complete" || !bundle.SameIDs(plans["A"].AssignedIDs(), d.Bundles) {
			t.Fatal(plans, err)
		}
	}
	d := assign(false, []string{first})
	inv.Installed = []string{first}
	beat(200)
	check() // no activation yet
	apply(d)
	check("first")
	if p, err := db.GetPipeline(t.Context(), "first"); err != nil || p.Description != "central" {
		t.Fatal(p, err)
	}
	inv.Ready = false
	beat(200)
	check()
	inv.Ready = true
	d = assign(false, []string{second})
	if !bundle.SameIDs(d.Bundles, []string{first, second}) {
		t.Fatal(d)
	}
	inv.Status = &bundle.Status{ID: d.ID, State: "failed"}
	beat(200)
	inv.Status = nil
	check("first")
	a = start()
	h.Sync = nil
	if !bundle.SameIDs(beat(200).Bootstrap.Assigned, []string{first}) {
		t.Fatal("failed plan replaced previous assignment")
	}
	h.Sync = inv
	beat(200)
	check("first")
	d = assign(true, []string{second})
	apply(d)
	check("second")
	// Even after a valid grant, a partial ACK cannot change the lock.
	bad := assign(false, []string{first})
	inv.Status = &bundle.Status{ID: bad.ID, State: "draining"}
	if beat(200).Sync.Activate != bad.ID {
		t.Fatal("missing grant")
	}
	inv.Status.State = "complete"
	beat(200)
	inv.Status = nil
	if p, err := db.Deployment(t.Context(), "A"); err != nil || p.State != "failed" || !bundle.SameIDs(p.AssignedIDs(), []string{second}) {
		t.Fatal(p, err)
	}
	check("second")
	cancelled := assign(false, []string{first})
	assertStatus(t, performRequest(a, "POST", "/api/v1/deployments/"+cancelled.ID+"/cancel", "", "admin"), 200)
	inv.Installed = nil
	if ctl := beat(200).Sync; ctl.Pull == nil || len(ctl.Pull.Manifests) != 1 || ctl.Pull.Manifests[0].Revision != second {
		t.Fatal("lost cache did not reconcile", ctl)
	}
	check()
	repair, err := db.Deployment(t.Context(), "A")
	if err != nil || !repair.Repair {
		t.Fatal(repair, err)
	}
	inv.Status = &bundle.Status{ID: repair.ID, State: "failed"}
	beat(200)
	inv.Status = nil
	if beat(200).Sync.Pull != nil {
		t.Fatal("failed repair loop")
	}
	apply(assign(true, []string{second}))
	check("second")
	apply(assign(true, []string{}))
	check()
	stale := assign(false, []string{first})
	stale.ProfileID = strings.Repeat("f", 64)
	if err := db.SaveDeployment(t.Context(), stale); err != nil {
		t.Fatal(err)
	}
	if beat(200).Sync.Pull != nil {
		t.Fatal("stale plan continued after profile change")
	}
	if p, err := db.Deployment(t.Context(), "A"); err != nil || p.State != "cancelled" {
		t.Fatal(p, err)
	}
	inv.ProfileID = stale.ProfileID
	if err := db.BlockHost(t.Context(), h.HostID, "unknown", "unresolved"); err != nil {
		t.Fatal(err)
	}
	if beat(200).Sync.Reconfigure {
		t.Fatal("profile switched while host blocked")
	}
	if err := db.UnblockHost(t.Context(), h.HostID); err != nil {
		t.Fatal(err)
	}
	if !beat(200).Sync.Reconfigure {
		t.Fatal("profile change ignored")
	}
	// Removing the catalog must also let a running Client return to monitoring.
	a.SetCatalog(nil)
	if control := beat(200).Sync; control == nil || !control.Reconfigure {
		t.Fatal("missing reconfiguration after catalog removal")
	}
	h.Sync = nil
	if ack := beat(200); ack.Sync != nil || ack.Bootstrap != nil {
		t.Fatal("monitor-only Server returned a deployment")
	}
}
