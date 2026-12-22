package peer

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"mahoujin/client/internal/resource"
	"mahoujin/contracts/bundle"
)

func TestReuseAcrossAssignments(t *testing.T) {
	const data = "model"
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(data)))
	r := resource.Resource{ID: "gpu", Enabled: true, Provider: "comfyui", BaseURL: "http://127.0.0.1:8188", Sync: &resource.Sync{Root: t.TempDir()}}
	var reads atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		reads.Add(1)
		http.ServeContent(w, req, "model", time.Time{}, strings.NewReader(data))
	}))
	defer srv.Close()
	prepare := func(name string) string {
		t.Helper()
		m := manager(t, "node", r)
		m.ConfigureServer(srv.URL, nil)
		f := bundle.File{Path: "models/vae/" + name + ".gguf", Size: int64(len(data)), SHA256: digest}
		pack := bundle.Manifest{Name: name, Version: "1", Files: []bundle.File{f}}.WithRevision()
		m.inventory.Status = &bundle.Status{}
		_, err := m.prepare(t.Context(), &bundle.Pull{ID: "plan", Token: "ticket", Manifests: []bundle.Manifest{pack}})
		if err != nil {
			t.Fatal(err)
		}
		return filepath.Join(r.Sync.Root, f.Path)
	}
	a, b := prepare("a"), prepare("b")
	first, err := os.Stat(a)
	if err != nil {
		t.Fatal(err)
	}
	second, err := os.Stat(b)
	if err != nil || !os.SameFile(first, second) || reads.Load() != 1 {
		t.Fatal("did not reuse verified content across restarts", err, reads.Load())
	}
	// A matching timestamp and size alone must never authorize a new link.
	if err := os.WriteFile(b, []byte("wrong"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(b, first.ModTime(), first.ModTime()); err != nil {
		t.Fatal(err)
	}
	c := prepare("c")
	if body, err := os.ReadFile(c); err != nil || string(body) != data || reads.Load() != 2 {
		t.Fatal("reused corrupt content", err, reads.Load())
	}
	m := manager(t, "node", r)
	if got, err := m.fileInfo(t.Context(), "models/vae/a.gguf"); err != nil || got.SHA256 == digest {
		t.Fatal("trusted a stale index entry after detecting corruption", err)
	}
}

func TestResumeNeverWritesThroughHardLinks(t *testing.T) {
	m := manager(t, "node", resource.Resource{ID: "gpu", Enabled: true, Sync: &resource.Sync{Root: t.TempDir()}})
	m.inventory.Status = &bundle.Status{}
	f := bundle.File{Path: "models/vae/demo.gguf", Size: 5, SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte("model")))}
	manual := filepath.Join(m.cfg.Root, "manual")
	part := filepath.Join(m.cfg.Root, m.dir, f.SHA256+".part")
	if err := os.WriteFile(manual, []byte("mo"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(manual, part); err != nil {
		t.Fatal(err)
	}
	tr := transfer{m, &bundle.Pull{}, http.DefaultClient}
	if _, err := tr.stage(t.Context(), f); err == nil || !strings.Contains(err.Error(), "硬链接") {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(manual); err != nil || string(got) != "mo" {
		t.Fatal("modified user file", err)
	}
	if err := os.WriteFile(manual, []byte("model"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := tr.stage(t.Context(), f); err != nil {
		t.Fatal("cannot recover completed part after interrupted install", err)
	}
}

func TestPrivateScratchExpiry(t *testing.T) {
	m := manager(t, "node", resource.Resource{ID: "gpu", Enabled: true, Sync: &resource.Sync{Root: t.TempDir()}})
	dir := filepath.Join(m.cfg.Root, m.dir)
	now := time.Now()
	keep, drop := strings.Repeat("a", 64), strings.Repeat("b", 64)
	cases := map[string]bool{keep + ".part": false, drop + ".part": true, ".pending-123": true, "active.json": false, "manual.part": false, "plugins-personal": false, "runtime-123": true}
	for name := range cases {
		path := filepath.Join(dir, name)
		if strings.HasPrefix(name, "runtime-") || strings.HasPrefix(name, "plugins-") {
			if err := os.Mkdir(path, 0700); err != nil {
				t.Fatal(err)
			}
		} else if err := os.WriteFile(path, []byte("data"), 0600); err != nil {
			t.Fatal(err)
		}
		old := now.Add(-31 * 24 * time.Hour)
		if err := os.Chtimes(path, old, old); err != nil {
			t.Fatal(err)
		}
	}
	m.cleanupScratch(now, map[string]bool{keep: true})
	for name, remove := range cases {
		_, err := os.Stat(filepath.Join(dir, name))
		if os.IsNotExist(err) != remove {
			t.Error(name, err)
		}
	}
}
