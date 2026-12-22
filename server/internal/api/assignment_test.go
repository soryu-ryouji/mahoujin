package api

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mahoujin/contracts/bundle"
	"mahoujin/server/internal/catalog"
	"mahoujin/server/internal/model"
	"mahoujin/server/internal/store"
)

const testSyncKey = "0123456789abcdef0123456789abcdef"

func testCatalog(t *testing.T, resource string, defs ...model.PipelineInput) *catalog.Catalog {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("TEST_CATALOG_KEY", testSyncKey)
	assets := filepath.Join(dir, "assets", "comfyui")
	if err := os.MkdirAll(assets, 0700); err != nil {
		t.Fatal(err)
	}
	config := "key_env='TEST_CATALOG_KEY'\n[runtime.comfyui]\nid='" + resource + "'\n"
	for _, def := range defs {
		filename := def.Name + ".json"
		data, err := json.Marshal(def)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(assets, filename), data, 0600); err != nil {
			t.Fatal(err)
		}
		config += "[[runtime.comfyui.pipelines]]\nname='" + def.Name + "'\nversion='1'\nfile='" + filename + "'\n"
	}
	path := filepath.Join(dir, "runtime.toml")
	if err := os.WriteFile(path, []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := catalog.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	c.Run(t.Context(), slog.New(slog.DiscardHandler))
	return c
}

func testReport(t *testing.T, h model.ClientHeartbeat) string {
	t.Helper()
	var challenge [32]byte
	rand.Read(challenge[:])
	h.Hello = hex.EncodeToString(challenge[:])
	h.Proof = bundle.ReportProof([]byte(testSyncKey), h.ClientID, h.HostID, h.WorkerURL, h.Hello, h.Sync)
	raw, err := json.Marshal(h)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "workflow") || strings.Contains(string(raw), "publications") {
		t.Fatal("workload leaked into report")
	}
	return string(raw)
}

// Set up a confirmed assignment for tests that exercise monitoring and jobs.
// The request goes through the real heartbeat route with no client definitions.
func assignedAgent(t *testing.T, a *API, h model.ClientHeartbeat, count int) model.ClientHeartbeat {
	t.Helper()
	packs := a.catalog.Snapshot().Offers[:count]
	p := a.catalog.Profile()
	h.Sync.Resource, h.Sync.ProfileID, h.Sync.Ready = p.ID, p.Digest(), true
	d, err := newDeployment(bundle.Request{Target: h.ClientID}, h.Sync, packs)
	if err != nil {
		t.Fatal(err)
	}
	d.State, d.Assigned = "complete", map[string]string{}
	for _, m := range packs {
		d.Assigned[m.Name] = m.Revision
	}
	h.Sync.Installed = d.AssignedIDs()
	if err := a.store.SaveDeployment(t.Context(), d); err != nil {
		t.Fatal(err)
	}
	return h
}

func reportWorker(t *testing.T, a *API, h model.ClientHeartbeat) {
	t.Helper()
	r := h.Resources[0]
	var defs []model.PipelineInput
	for _, pub := range r.Publications {
		defs = append(defs, *pub.Definition)
	}
	a.SetCatalog(testCatalog(t, r.ID, defs...))
	h.Resources = nil
	h.Sync = &bundle.Inventory{Binding: r.Binding}
	h = assignedAgent(t, a, h, len(defs))
	assertStatus(t, performRequest(a, "POST", bundle.HeartbeatPath, testReport(t, h), a.clientToken), 200)
}

// Generic scheduler fixtures do not need a Client protocol or network route.
func seedRoutes(t *testing.T, db *store.Store, h model.ClientHeartbeat) []string {
	t.Helper()
	h.Resources = append([]model.ClientResource(nil), h.Resources...)
	_, warnings, err := db.ApplyHeartbeat(t.Context(), &h, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return warnings
}
