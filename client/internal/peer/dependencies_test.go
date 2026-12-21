package peer

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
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
	"mahoujin/contracts/model"
)

func TestSplitPipelineDeployment(t *testing.T) {
	t.Setenv("TEST_SYNC", strings.Repeat("k", 32))
	blobs := map[string][]byte{}
	add := func(path string, data []byte) bundle.File {
		f := bundle.File{Path: path, Size: int64(len(data)), SHA256: fmt.Sprintf("%x", sha256.Sum256(data))}
		blobs[f.SHA256] = data
		return f
	}
	weight := add("models/vae/shared.gguf", []byte("shared model"))
	sign := func(b bundle.Manifest) bundle.Manifest {
		b.Revision = b.ID()
		b.Signature = bundle.MAC([]byte(os.Getenv("TEST_SYNC")), "manifest-v1", bundle.Server, b.Revision)
		return b
	}
	models := sign(bundle.Manifest{Name: "models", Version: "1", Files: []bundle.File{weight}})
	pipeline := func(name string) bundle.Manifest {
		d := model.PipelineInput{Name: name, Kind: "3d", Provider: "comfyui", Description: name, Config: json.RawMessage(`{"workflow":{"1":{"class_type":"VAELoader","inputs":{"vae_name":"shared.gguf"}}}}`)}
		pub, err := d.Publication()
		if err != nil {
			t.Fatal(err)
		}
		body, _ := json.Marshal(pub.Definition)
		return sign(bundle.Manifest{Name: name, Version: "1", DependsOn: []string{models.Revision}, Pipelines: []bundle.File{add(name, body)}})
	}
	game, detail := pipeline("game"), pipeline("detail")
	old := sign(bundle.Manifest{Name: "both", Version: "1", Files: models.Files, Pipelines: []bundle.File{game.Pipelines[0], detail.Pipelines[0]}})
	both := sign(bundle.Manifest{Name: "both", Version: "2", DependsOn: []string{game.Revision, detail.Revision}})
	var downloads atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/object_info" {
			fmt.Fprint(w, `{"VAELoader":{"input":{"required":{"vae_name":[["shared.gguf"]]}}}}`)
			return
		}
		downloads.Add(1)
		http.ServeContent(w, r, "blob", time.Time{}, bytes.NewReader(blobs[filepath.Base(r.URL.Path)]))
	}))
	defer server.Close()
	for _, legacy := range []bool{false, true} {
		t.Run(fmt.Sprintf("legacy=%t", legacy), func(t *testing.T) {
			downloads.Store(0)
			r := resource.Resource{ID: "gpu", Provider: "comfyui", Enabled: true, BaseURL: server.URL, Sync: &resource.Sync{Root: t.TempDir(), KeyEnv: "TEST_SYNC"}}
			m := manager(t, "A", r)
			m.ConfigureServer(server.URL, nil)
			prepare := func(id string, packs ...bundle.Manifest) *bundle.Control {
				c := &bundle.Control{Pull: &bundle.Pull{ID: id, Resource: "gpu", Token: "ticket", Manifests: packs}}
				m.Advance(t.Context(), c, "host", "token")
				m.wg.Wait()
				return c
			}
			deploy := func(id string, reuse int64, packs ...bundle.Manifest) {
				t.Helper()
				c := prepare(id, packs...)
				st := m.Status().Status
				c.Activate = id
				if st.State != "draining" || st.Reused != reuse || m.Advance(t.Context(), c, "host", "token") == nil {
					t.Fatal(id, m.Status().Status)
				}
			}
			if legacy {
				deploy("legacy", 0, old)
				prepare("conflict", old, models, game)
				if st := m.Status().Status; st.State != "failed" || !strings.Contains(st.Message, "both") || len(m.Status().Installed) != 1 {
					t.Fatal("old bundle silently replaced", st)
				}
			} else {
				deploy("first", 0, models, game)
				if defs := m.Resources()[0].Definitions; len(defs) != 1 || defs[0].Name != "game" || downloads.Load() != 2 {
					t.Fatal("expected only game and its model")
				}
				deploy("second", weight.Size, models, game, detail)
				if len(m.Resources()[0].Definitions) != 2 || len(m.Status().Installed) != 3 {
					t.Fatal("adding detail replaced game or duplicated shared models")
				}
			}
			deploy("upgrade", weight.Size, models, game, detail, both)
			r.Sync.Bootstrap.Assigned = m.Status().Installed
			restored := manager(t, "A", r)
			if len(restored.Status().Installed) != 4 || len(restored.Resources()[0].Definitions) != 2 || downloads.Load() != 3 {
				t.Fatal("expected only two pipeline downloads and one model download", downloads.Load())
			}
		})
	}
}

func TestDependencyResumeAfterDisconnect(t *testing.T) {
	t.Setenv("TEST_SYNC", strings.Repeat("k", 32))
	r := resource.Resource{ID: "gpu", Provider: "comfyui", Enabled: true, BaseURL: "http://127.0.0.1:8188", Sync: &resource.Sync{Root: t.TempDir(), KeyEnv: "TEST_SYNC"}}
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
	c := &bundle.Control{Pull: &bundle.Pull{ID: "missing", Resource: "gpu", Token: "ticket", Manifests: []bundle.Manifest{root}}}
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
	r.Sync.Bootstrap.Assigned = m.Status().Installed
	if len(manager(t, "A", r).Status().Installed) != 2 {
		t.Fatal("dependency chain did not survive restart")
	}
	dep.Version = "v2"
	c.Activate = ""
	c.Pull.ID = "upgrade"
	c.Pull.Manifests = []bundle.Manifest{sign(dep), root}
	advance()
	m.wg.Wait()
	if st := m.Status().Status; st.State != "failed" || !strings.Contains(st.Message, "依赖") || hits.Load() != 2 {
		t.Fatal("broke installed parent", st)
	}
}
