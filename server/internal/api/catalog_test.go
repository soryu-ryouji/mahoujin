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
	req := bundle.Request{Source: bundle.Server, Target: "gpu"}
	inv := &bundle.Inventory{AcceptServer: true, PluginPins: bundle.PluginPins{archive: digest}}
	if _, err := newDeployment(req, inv, []bundle.Manifest{m}); err == nil {
		t.Fatal("missing wheel pin")
	}
	inv.PluginPins[wheel] = digest
	if d, err := newDeployment(req, inv, []bundle.Manifest{m}); err != nil || d.Total != 3 {
		t.Fatal(d, err)
	}
	req.Source = "peer"
	if _, err := newDeployment(req, inv, []bundle.Manifest{m}); err == nil {
		t.Fatal("executable from a peer")
	}
}

func TestInitialServerDeployment(t *testing.T) {
	root := t.TempDir()
	key := strings.Repeat("k", 32)
	t.Setenv("TEST_KEY", key)
	data := []byte("test-model")
	digest := fmt.Sprintf("%x", sha256.Sum256(data))
	config := fmt.Sprintf(`key_env='TEST_KEY'
[[targets]]
client_id='client-a'
bundles=['starter']
[[bundles]]
name='starter'
version='1'
[[bundles.files]]
url='https://huggingface.co/demo/repo/resolve/main/file.gguf'
sha256='%s'
path='models/vae/file.gguf'
`, digest)
	file := filepath.Join(root, "catalog.toml")
	if err := os.WriteFile(file, []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := catalog.Load(file, root)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(root, "catalog/sha256", digest), data, 0600); err != nil {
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
	h.Resources[0].Publications = nil
	h.Sync = &bundle.Inventory{Resource: h.Resources[0].ID, AcceptServer: true, AcceptFrom: []string{"mirror"}}
	beat := func(h model.ClientHeartbeat) *bundle.Control {
		t.Helper()
		body, _ := json.Marshal(h)
		res := performRequest(app, "POST", "/api/v1/client/heartbeat", string(body), "worker")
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
	p := beat(h).Pull
	if p == nil || p.Source != bundle.Server || p.Mirror != "" || p.Endpoint != "" {
		t.Fatal(p)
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
	mirror.Sync = &bundle.Inventory{Resource: h.Sync.Resource, AcceptServer: true, Installed: []string{p.Manifests[0].Revision}}
	if len(beat(mirror).Grants) != 0 {
		t.Fatal("sharing without opt-in")
	}
	mirror.Sync.ShareCache = true
	if len(beat(mirror).Grants) != 1 {
		t.Fatal("mirror not authorized")
	}
	if pull := beat(h).Pull; pull.Mirror != "mirror" || pull.Source != bundle.Server || pull.Endpoint != mirror.WorkerURL {
		t.Fatal(pull)
	}
	assertStatus(t, performRequest(app, "POST", "/api/v1/deployments/"+p.ID+"/cancel", "", "admin"), 200)
	if beat(h).Pull != nil || len(beat(mirror).Grants) > 0 {
		t.Fatal("cancelled bootstrap plan recreated")
	}
	assertStatus(t, get("worker", proof), 404)
}
