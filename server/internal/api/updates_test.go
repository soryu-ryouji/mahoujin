package api

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mahoujin/contracts/release"
	"mahoujin/server/internal/model"
	"mahoujin/server/internal/provider"
	"mahoujin/server/internal/scheduler"
	"mahoujin/server/internal/store"
)

func TestUpdateDistributionAndDrain(t *testing.T) {
	ctx := t.Context()
	db, err := store.Open(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	app := New(db, scheduler.New(db, provider.NewRemoteRegistry("worker", db), t.TempDir(), nil), "admin", "", nil)
	app.SetClientToken("worker")
	root := t.TempDir()
	app.SetUpdateDir(root)
	const platform = "windows-amd64"
	data := []byte("client")
	m := release.Manifest{Platform: platform, Version: "1.10.0", Size: int64(len(data)), SHA256: fmt.Sprintf("%x", sha256.Sum256(data))}
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	m.Sign(priv)
	dir := filepath.Join(root, platform)
	if err = os.Mkdir(dir, 0755); err != nil {
		t.Fatal(err)
	}
	meta, _ := json.Marshal(m)
	if err = os.WriteFile(filepath.Join(dir, "latest.json"), meta, 0644); err != nil {
		t.Fatal(err)
	}
	if app.latest(platform) != nil {
		t.Fatal("incomplete release offered")
	}
	if err = os.WriteFile(filepath.Join(dir, m.SHA256+".bin"), data, 0644); err != nil {
		t.Fatal(err)
	}
	route := release.DownloadPath + platform + "/" + m.SHA256
	for _, token := range []string{"", "admin"} {
		assertStatus(t, performRequest(app, http.MethodGet, route, "", token), 401)
	}
	assertStatus(t, performRequest(app, "GET", route+"1", "", "worker"), 404)
	r := performRequest(app, "GET", route, "", "worker")
	assertStatus(t, r, 200)
	if r.Body.String() != string(data) {
		t.Fatal("incorrect binary")
	}
	var h model.ClientHeartbeat
	b, err := os.ReadFile("../../../contracts/client-heartbeat.v1.example.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(b, &h); err != nil {
		t.Fatal(err)
	}
	app.SetCatalog(testCatalog(t, h.Sync.Resource, testDefinition(t, `{"name":"test","provider":"comfyui","kind":"image","config":{"workflow":{"1":{"class_type":"Test","inputs":{}}}}}`)))
	h = assignedAgent(t, app, h, 1)
	h.Software = &release.Status{Platform: platform, Version: "1.9.0", State: "idle"}
	beat := func(state string, offer, ready bool) {
		t.Helper()
		h.Software.State = state
		body := testReport(t, h)
		resp := performRequest(app, "POST", "/api/v1/client/heartbeat", string(body), "worker")
		assertStatus(t, resp, 200)
		var ack struct {
			Update       *release.Manifest
			RestartReady bool
		}
		if err := json.Unmarshal(resp.Body.Bytes(), &ack); err != nil {
			t.Fatal(err)
		}
		if (ack.Update != nil) != offer || (ack.Update != nil && *ack.Update != m) || ack.RestartReady != ready {
			t.Fatalf("%s: %s", state, resp.Body)
		}
	}
	beat("idle", true, false)
	clients := performRequest(app, "GET", "/api/v1/clients", "", "admin").Body.String()
	if !strings.Contains(clients, `"latestVersion":"1.10.0"`) || !strings.Contains(clients, `"version":"1.9.0"`) {
		t.Fatal(clients)
	}
	n, err := db.GetNode(ctx, store.NodeID(h.ClientID, h.Sync.Resource))
	if err != nil {
		t.Fatal(err)
	}
	if err = db.UpdateNodeHealth(ctx, n.ID, n.Provider, n.BaseURL, n.Binding, model.HealthOnline, "ok", time.Now()); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"old", "new"} {
		if _, _, err = db.CreateJob(ctx, model.Job{ID: id, IdempotencyKey: id, Pipeline: n.Pipelines[0], Provider: n.Provider, Kind: "image", Input: []byte("{}"), Status: model.JobQueued}); err != nil {
			t.Fatal(err)
		}
	}
	claim := func(id string, want bool) {
		t.Helper()
		if ok, err := db.ClaimJob(ctx, id, n, n.Pipelines[0], time.Now()); err != nil || ok != want {
			t.Fatalf("%s claim: %t %v", id, ok, err)
		}
	}
	claim("old", true)
	beat("draining", true, false)
	if err := db.FinishJob(ctx, "old", model.JobSucceeded, ""); err != nil {
		t.Fatal(err)
	}
	claim("new", false)
	if err := db.BlockHost(ctx, n.HostID, "old", "unknown"); err != nil {
		t.Fatal(err)
	}
	beat("draining", true, false)
	if err := db.UnblockHost(ctx, n.HostID); err != nil {
		t.Fatal(err)
	}
	// An unlock deliberately invalidates the previous provider health check.
	if err = db.UpdateNodeHealth(ctx, n.ID, n.Provider, n.BaseURL, n.Binding, model.HealthOnline, "ok", time.Now()); err != nil {
		t.Fatal(err)
	}
	beat("draining", true, true)
	claim("new", false)
	h.Software.Version = m.Version
	beat("verifying", false, true)
	claim("new", false)
	beat("idle", false, false)
	claim("new", true)
	h.Software.Version = "0.0.0"
	h.Software.Platform = "linux-amd64"
	beat("idle", false, false)
	h.Software.Platform = "../"
	invalid := testReport(t, h)
	assertStatus(t, performRequest(app, "POST", "/api/v1/client/heartbeat", string(invalid), "worker"), 400)
}
