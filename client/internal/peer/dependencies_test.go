package peer

import (
	"bytes"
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

func TestDependencyResumeAfterDisconnect(t *testing.T) {
	t.Setenv("TEST_SYNC", strings.Repeat("k", 32))
	r := resource.Resource{ID: "gpu", Provider: "comfyui", Enabled: true, BaseURL: "http://127.0.0.1:8188", Sync: &resource.Sync{Root: t.TempDir(), KeyEnv: "TEST_SYNC", AcceptServer: true}}
	m := manager(t, "A", r)
	sign := func(b bundle.Manifest) bundle.Manifest {
		b.Revision = b.ID()
		b.Signature = m.mac("manifest-v1", bundle.Server, b.Revision)
		return b
	}
	data := []byte("a shared model")
	file := bundle.File{Path: "models/vae/test.gguf", Size: int64(len(data)), SHA256: fmt.Sprintf("%x", sha256.Sum256(data))}
	dep := sign(bundle.Manifest{Name: "base", Version: "v1", Files: []bundle.File{file}})
	root := sign(bundle.Manifest{Name: "B", Version: "v1", DependsOn: []string{dep.Revision}})
	var hits atomic.Int32
	started := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Range") != fmt.Sprintf("bytes=4-%d", file.Size-1) {
			t.Error("lost partial file")
		}
		if hits.Add(1) == 1 {
			close(started)
			select {
			case <-r.Context().Done():
			case <-time.After(5 * time.Second):
				t.Error("download did not pause")
			}
			return
		}
		http.ServeContent(w, r, "model", time.Time{}, bytes.NewReader(data))
	}))
	defer server.Close()
	m.ConfigureServer(server.URL, nil)
	c := &bundle.Control{Pull: &bundle.Pull{ID: "missing", Source: bundle.Server, Resource: "gpu", Token: "ticket", Manifests: []bundle.Manifest{root}}}
	advance := func() { m.Advance(t.Context(), c, "host", "token") }
	advance()
	m.wg.Wait()
	if st := m.Status().Status; st.State != "failed" || !strings.Contains(st.Message, "依赖") || hits.Load() != 0 {
		t.Fatal(st)
	}
	if err := os.WriteFile(filepath.Join(r.Sync.Root, m.dir, file.SHA256+".part"), data[:4], 0600); err != nil {
		t.Fatal(err)
	}
	c.Pull.ID = "plan"
	c.Pull.Manifests = []bundle.Manifest{dep, root}
	advance()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("no transfer")
	}
	m.Disconnected()
	m.wg.Wait()
	if st := m.Status().Status; st.State == "failed" {
		t.Fatal("disconnect ended the plan", st)
	}
	advance()
	m.wg.Wait()
	if st := m.Status().Status; st.State != "draining" || st.Reused != 4 || hits.Load() != 2 {
		t.Fatal(st)
	}
	m.Disconnected()
	c.Activate = c.Pull.ID
	advance()
	if st := m.Status(); st.Status.State != "complete" || len(st.Installed) != 2 {
		t.Fatal(st)
	}
	m.Disconnected()
	if m.Status().Status.State != "complete" {
		t.Fatal("lost completion ack")
	}
	if len(manager(t, "A", r).Status().Installed) != 2 {
		t.Fatal("dependency chain did not survive restart")
	}
	dep.Version = "v2"
	c.Activate = ""
	c.Pull.ID = "upgrade"
	c.Pull.Manifests = []bundle.Manifest{sign(dep)}
	advance()
	m.wg.Wait()
	if st := m.Status().Status; st.State != "failed" || !strings.Contains(st.Message, "依赖") || hits.Load() != 2 {
		t.Fatal("broke installed parent", st)
	}
}
