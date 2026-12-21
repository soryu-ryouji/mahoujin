package peer

import (
	"archive/zip"
	"bytes"
	"context"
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

func pinnedZip(t *testing.T, name string) ([]byte, bundle.File) {
	t.Helper()
	var data bytes.Buffer
	zw := zip.NewWriter(&data)
	if name == "ComfyUI_windows_portable/ComfyUI/main.py" {
		w, err := zw.Create("ComfyUI_windows_portable/python_embeded/python.exe")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte("mock")); err != nil {
			t.Fatal(err)
		}
	}
	w, err := zw.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = w.Write([]byte("mock")); err != nil {
		t.Fatal(err)
	}
	if err = zw.Close(); err != nil {
		t.Fatal(err)
	}
	return data.Bytes(), bundle.File{Path: "runtimes/test.zip", SHA256: fmt.Sprintf("%x", sha256.Sum256(data.Bytes())), Size: int64(data.Len())}
}
func TestFirstInstallAndCacheFallback(t *testing.T) {
	t.Setenv("TEST_SYNC", strings.Repeat("k", 32))
	data, file := pinnedZip(t, "ComfyUI_windows_portable/ComfyUI/main.py")
	makeClient := func(id string) *Manager {
		return manager(t, id, resource.Resource{ID: "gpu", Provider: "comfyui", Enabled: true, BaseURL: "http://127.0.0.1:8188", Start: &resource.Start{}, Sync: &resource.Sync{Root: filepath.Join(t.TempDir(), "empty"), KeyEnv: "TEST_SYNC", TrustedCode: true, ShareCache: true, AcceptFrom: []string{"first"}, RuntimeSHA256: file.SHA256, Bootstrap: &bundle.Bootstrap{Profile: bundle.Profile{ID: "gpu", Portable: file.Path}}}})
	}
	first := makeClient("first")
	pack := bundle.Manifest{Name: "runtime", Version: "v1", Files: []bundle.File{file}}
	pack.Revision = pack.ID()
	pack.Signature = first.mac("manifest-v1", bundle.Server, pack.Revision)
	peerPack := pack
	peerPack.Signature = first.mac("manifest-v1", "first", peerPack.Revision)
	if first.trusted(peerPack) {
		t.Fatal("accepted executable from peer catalog")
	}
	var centralHits, peerHits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		centralHits.Add(1)
		if !strings.HasPrefix(r.URL.Path, bundle.ServerPrefix) || r.Header.Get("Authorization") != "Bearer token" || r.Header.Get("X-Mahoujin-Proof") == "" {
			t.Error("wrong Server authorization")
		}
		http.ServeContent(w, r, "file", time.Time{}, bytes.NewReader(data))
	}))
	defer server.Close()
	var offline atomic.Bool
	mirror := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		peerHits.Add(1)
		if r.Header.Get("Authorization") == "Bearer token" || r.Header.Get("X-Mahoujin-Proof") != "" {
			t.Error("central credential sent to peer")
		}
		if offline.Load() {
			http.Error(w, "offline", 503)
			return
		}
		first.ServeHTTP(w, r)
	}))
	defer mirror.Close()
	deploy := func(m *Manager, peer bool) {
		t.Helper()
		started := 0
		m.ConfigureServer(server.URL, func(context.Context) error {
			started++
			return m.checkPortable(file)
		})
		if !m.WaitForDeployment() || started != 0 {
			t.Fatal("runtime started without assignment")
		}
		pull := &bundle.Pull{ID: "plan", Resource: "gpu", Token: "ticket", Manifests: []bundle.Manifest{pack}}
		if peer {
			pull.Mirror = "first"
			pull.Endpoint = mirror.URL
			first.Advance(t.Context(), &bundle.Control{Grants: []bundle.Grant{{Target: m.id, Token: pull.Token, Bundles: []string{pack.Revision}}}}, "host", "token")
		}
		m.Advance(t.Context(), &bundle.Control{Pull: pull}, "host", "token")
		m.wg.Wait()
		if s := m.Status().Status; s.State != "draining" || s.Done != file.Size {
			t.Fatal(s)
		}
		if m.Advance(t.Context(), &bundle.Control{Pull: pull, Activate: pull.ID}, "host", "token") == nil {
			t.Fatal(m.Status())
		}
		if started != 1 || m.WaitForDeployment() {
			t.Fatal("runtime must start exactly once after archive verification")
		}
		got, err := os.ReadFile(filepath.Join(m.cfg.Root, "runtimes/test/ComfyUI_windows_portable/ComfyUI/main.py"))
		if err != nil || string(got) != "mock" {
			t.Fatal(err)
		}
	}
	deploy(first, false)
	deploy(makeClient("second"), true)
	if centralHits.Load() != 1 || peerHits.Load() != 1 {
		t.Fatal("cache did not offload Server", centralHits.Load(), peerHits.Load())
	}
	offline.Store(true)
	deploy(makeClient("third"), true)
	if centralHits.Load() != 2 || peerHits.Load() != 2 {
		t.Fatal("Server did not take over")
	}
}
func TestRejectUnpinnedOrUnsafeRuntime(t *testing.T) {
	t.Setenv("TEST_SYNC", strings.Repeat("k", 32))
	for _, name := range []string{"../outside", "C:/bad", "/absolute", "safe/bin"} {
		data, f := pinnedZip(t, name)
		root := t.TempDir()
		m := manager(t, "new", resource.Resource{ID: "gpu", Enabled: true, Sync: &resource.Sync{Root: root, KeyEnv: "TEST_SYNC", TrustedCode: true, RuntimeSHA256: f.SHA256}})
		if err := m.ensureDir("runtimes"); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, f.Path), data, 0600); err != nil {
			t.Fatal(err)
		}
		if name == "safe/bin" {
			m.cfg.RuntimeSHA256 = strings.Repeat("a", 64)
		}
		if err := m.extractRuntime(t.Context(), f); err == nil {
			t.Fatalf("accepted %s", name)
		}
		if _, err := m.root.Stat("runtimes/test"); !os.IsNotExist(err) {
			t.Fatal("partial extraction exposed")
		}
	}
}
