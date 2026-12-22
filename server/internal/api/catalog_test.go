package api

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mahoujin/contracts/bundle"
	"mahoujin/server/internal/catalog"
	"mahoujin/server/internal/model"
	"mahoujin/server/internal/provider"
	"mahoujin/server/internal/scheduler"
	"mahoujin/server/internal/store"
)

func TestPluginAdmission(t *testing.T) {
	const archive = "plugins/Example/plugin.zip"
	const wheel = "plugins/Example/test-1-py3-none-any.whl"
	digest := strings.Repeat("a", 64)
	m := bundle.Manifest{Name: "plugin", Files: []bundle.File{{Path: archive, SHA256: digest, Size: 1}, {Path: wheel, SHA256: digest, Size: 2}}, RequiredNodes: []string{"Example"}}
	req := bundle.Request{Target: "gpu"}
	inv := &bundle.Inventory{}
	if _, err := newDeployment(req, inv, []bundle.Manifest{m}); err == nil {
		t.Fatal("code without a trusted key")
	}
	inv.TrustedCode = true
	if _, err := newDeployment(req, inv, []bundle.Manifest{m}); err == nil {
		t.Fatal("wheel without Python")
	}
	inv.ExternalPython = true
	if d, err := newDeployment(req, inv, []bundle.Manifest{m}); err != nil || d.Total != 3 {
		t.Fatal(d, err)
	}
}

func TestOnlineClientDeploymentWithDependencies(t *testing.T) {
	root := t.TempDir()
	key := strings.Repeat("k", 32)
	t.Setenv("TEST_KEY", key)
	data := []byte("test-model")
	digest := fmt.Sprintf("%x", sha256.Sum256(data))
	config := fmt.Sprintf(`key_env='TEST_KEY'
[[runtime.comfyui.entries]]
name='starter'
version='1'
depends_on=['model']
[[runtime.comfyui.assets]]
name='model'
version='1'
[[runtime.comfyui.assets.files]]
url='https://huggingface.co/demo/repo/resolve/main/file.gguf'
sha256='%s'
path='models/vae/file.gguf'
`, digest)
	file := filepath.Join(root, "runtime.toml")
	if err := os.WriteFile(file, []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := catalog.Load(file)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(root, "assets/comfyui/downloads/sha256", digest), data, 0600); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(filepath.Join(root, "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	app := New(db, scheduler.New(db, provider.NewRemoteRegistry("worker", db), root, nil), "admin", "", nil)
	app.SetClientToken("worker")
	app.SetCatalog(c)
	sample, err := os.ReadFile("../../../contracts/client-heartbeat.v1.example.json")
	if err != nil {
		t.Fatal(err)
	}
	var h model.ClientHeartbeat
	if err = json.Unmarshal(sample, &h); err != nil {
		t.Fatal(err)
	}

	h.Hello = strings.Repeat("b", 64)
	h.Resources = nil
	h.Sync = &bundle.Inventory{Resource: c.Profile().ID, ProfileID: c.Profile().Digest(), Binding: strings.Repeat("d", 64), AcceptFrom: []string{"mirror"}}
	beat := func(h model.ClientHeartbeat) *bundle.Control {
		t.Helper()
		h.Proof = bundle.ReportProof([]byte(key), h.ClientID, h.HostID, h.WorkerURL, h.Hello, h.Sync)
		body, _ := json.Marshal(h)
		res := performRequest(app, "POST", bundle.HeartbeatPath, string(body), "worker")
		assertStatus(t, res, 200)
		var ack struct{ Sync *bundle.Control }
		if err := json.Unmarshal(res.Body.Bytes(), &ack); err != nil {
			t.Fatal(err)
		}
		return ack.Sync
	}
	if beat(h).Pull != nil {
		t.Fatal("offered uncached files")
	}
	c.Run(t.Context(), slog.New(slog.DiscardHandler))
	if beat(h).Pull != nil {
		t.Fatal("registration triggered a deployment")
	}
	offers := c.Snapshot().Offers
	if len(offers) != 2 || offers[1].Name != "starter" {
		t.Fatal(offers)
	}
	deploy := func(target string, status int) bundle.Deployment {
		t.Helper()
		body, _ := json.Marshal(bundle.Request{Target: target, Bundles: []string{offers[1].Revision}})
		res := performRequest(app, "POST", "/api/v1/deployments", string(body), "admin")
		assertStatus(t, res, status)
		var d bundle.Deployment
		if status == 202 {
			if err := json.Unmarshal(res.Body.Bytes(), &d); err != nil {
				t.Fatal(err)
			}
		}
		return d
	}
	deploy("not-connected", 400)
	d := deploy(h.ClientID, 202)
	if len(d.Bundles) != 2 || d.Bundles[0] != offers[0].Revision || d.Bundles[1] != offers[1].Revision || d.Total != int64(len(data)) || strings.Join(d.Names, ",") != "model@1,starter@1" {
		t.Fatal(d)
	}
	p := beat(h).Pull
	if p == nil || p.Mirror != "" || p.Endpoint != "" {
		t.Fatal(p)
	}
	if len(p.Manifests) != 2 || p.Manifests[0].Name != "model" || p.Manifests[1].Name != "starter" {
		t.Fatal("omitted dependency", p)
	}
	url := bundle.ServerPrefix + p.ID + "/" + digest
	get := func(token, proof string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", url, nil)
		r.Header.Set("Range", "bytes=0-3")
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("X-Mahoujin-Proof", proof)
		w := httptest.NewRecorder()
		app.ServeHTTP(w, r)
		return w
	}
	proof := bundle.MAC([]byte(key), "server-blob-v1", p.Token, p.ID, h.ClientID, digest)
	assertStatus(t, get("admin", proof), 401)
	assertStatus(t, get("worker", ""), 404)
	actual := get("worker", proof)
	assertStatus(t, actual, 206)
	if actual.Body.String() != "test" {
		t.Fatal(actual.Body.String())
	}
	mirror := h
	mirror.ClientID = "mirror"
	mirror.WorkerURL = "http://10.0.0.8:9100"
	mirror.HostID = "host-b"
	mirror.Sync = &bundle.Inventory{Resource: h.Sync.Resource, ProfileID: c.Profile().Digest(), Binding: h.Sync.Binding, Installed: []string{p.Manifests[0].Revision}}
	if ctl := beat(mirror); len(ctl.Grants) != 0 || ctl.Pull != nil {
		t.Fatal("new Client received someone else's plan or an unauthorized grant")
	}
	mirror.Sync.ShareCache = true
	if len(beat(mirror).Grants) != 1 {
		t.Fatal("mirror not authorized")
	}
	if pull := beat(h).Pull; pull.Mirror != "mirror" || pull.Endpoint != mirror.WorkerURL {
		t.Fatal(pull)
	}
	assertStatus(t, performRequest(app, "POST", "/api/v1/deployments/"+p.ID+"/cancel", "", "admin"), 200)
	if beat(h).Pull != nil || len(beat(mirror).Grants) > 0 {
		t.Fatal("cancelled plan recreated")
	}
	assertStatus(t, get("worker", proof), 404)

	// The second Client already has the dependency. A new Server session
	// and address must preserve the plan for that identity, not the IP.
	d = deploy(mirror.ClientID, 202)
	app = New(db, scheduler.New(db, provider.NewRemoteRegistry("worker", db), root, nil), "admin", "", nil)
	app.SetClientToken("worker")
	app.SetCatalog(c)
	if beat(h).Pull != nil {
		t.Fatal("plan moved to another Client")
	}
	mirror.WorkerURL = "http://10.0.0.9:9200"
	if pull := beat(mirror).Pull; pull == nil || pull.ID != d.ID || len(pull.Manifests) != 2 || pull.Manifests[0].Name != "model" {
		t.Fatal(pull)
	}
}
