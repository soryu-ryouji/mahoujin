package peer

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"mahoujin/client/internal/resource"
	"mahoujin/client/worker"
	"mahoujin/contracts/bundle"
	"mahoujin/contracts/model"
)

func manager(t *testing.T, id string, r resource.Resource) *Manager {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	m, err := New(ctx, id, "token", []resource.Resource{r}, slog.New(slog.DiscardHandler))
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	t.Cleanup(func() { cancel(); m.Close() })
	return m
}

func TestDeploy(t *testing.T) {
	t.Setenv("TEST_PEER_KEY", strings.Repeat("a", 32))
	const name = "models/vae/demo.safetensors"
	const asset = "input/shared/ref.png"
	const body = "model bytes"
	const ticket = "per-deployment-secret"
	comfy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/object_info" {
			t.Errorf("unexpected inference: %s", r.URL.Path)
		}
		fmt.Fprint(w, `{"VAELoader":{"input":{"required":{"vae_name":[["demo.safetensors"]]}}}}`)
	}))
	defer comfy.Close()
	base := resource.Resource{ID: "gpu", Provider: "comfyui", Enabled: true, BaseURL: comfy.URL}
	src := base
	src.Definitions = []model.PipelineInput{{Name: "demo", Provider: "comfyui", Kind: "image", Description: "demo", Config: json.RawMessage(`{"workflow":{"1":{"class_type":"VAELoader","inputs":{"vae_name":"demo.safetensors"}}}}`)}}
	src.Sync = &resource.Sync{Root: t.TempDir(), KeyEnv: "TEST_PEER_KEY", Bundles: []resource.Bundle{{Name: "assets", Version: "1", Pipelines: []string{"demo"}, Files: []string{name, asset}}}}
	put := func(root, path, text string) {
		t.Helper()
		p := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	put(src.Sync.Root, name, body)
	put(src.Sync.Root, asset, "png")
	sender := manager(t, "src", src)
	w, err := worker.New("src", "source-host", "token", []resource.Resource{src})
	if err != nil {
		t.Fatal(err)
	}
	sender.Index(t.Context(), w.Resources())
	sender.wg.Wait()
	offers := sender.Status().Offers
	if len(offers) != 1 {
		t.Fatal(sender.Status())
	}
	manifest := offers[0]
	file := manifest.Files[0]
	grant := bundle.Grant{Target: "dest", Token: ticket, Bundles: []string{manifest.Revision}}
	sender.Advance(t.Context(), &bundle.Control{Grants: []bundle.Grant{grant}}, "", "")
	now := time.Now()
	for _, auth := range []string{"Bearer token", sender.proof(ticket, "src", "wrong", file.SHA256, now.Unix()/60), sender.proof(ticket, "src", "dest", file.SHA256, now.Unix()/60-10)} {
		r := httptest.NewRequest("GET", bundle.Prefix+file.SHA256, nil)
		r.Header.Set("Authorization", auth)
		res := httptest.NewRecorder()
		sender.ServeHTTP(res, r)
		if res.Code != 401 {
			t.Fatalf("unauthorized read returned %d", res.Code)
		}
	}
	var downloads, requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if strings.Contains(r.Header.Get("Authorization"), ticket) {
			t.Error("ticket leaked")
		}
		if r.URL.Path == bundle.Prefix+file.SHA256 {
			if r.Header.Get("Range") != "bytes=4-10" {
				t.Errorf("not resumed: %s", r.Header.Get("Range"))
			}
			downloads.Add(1)
		}
		sender.ServeHTTP(w, r)
	}))
	defer srv.Close()
	control := bundle.Control{Pull: &bundle.Pull{Source: "src", Endpoint: srv.URL, Resource: "gpu", ID: "plan", Token: ticket, Manifests: offers}}
	base.Sync = &resource.Sync{Root: t.TempDir(), KeyEnv: "TEST_PEER_KEY", AcceptFrom: []string{"src"}}
	dest := manager(t, "dest", base)
	put(base.Sync.Root, filepath.Join(dest.dir, file.SHA256+".part"), body[:4])
	put(base.Sync.Root, asset, "png")
	dest.Advance(t.Context(), &control, "host", "token")
	dest.wg.Wait()
	if s := dest.Status().Status; s.State != "draining" || s.Reused != 7 || s.Done != 14 || downloads.Load() != 1 {
		t.Fatalf("status %+v downloads %d", s, downloads.Load())
	}
	if dest.Advance(t.Context(), &control, "host", "token") != nil || len(dest.Resources()[0].Definitions) != 0 {
		t.Fatal("activated without drain")
	}
	control.Activate = "plan"
	live := dest.Advance(t.Context(), &control, "host", "token")
	if live == nil || live.Resources()[0].Publications[0].Digest != manifest.Pipelines[0].SHA256 || dest.Status().Status.State != "complete" {
		t.Fatal(dest.Status().Status)
	}
	restored := manager(t, "dest", base)
	if len(restored.Resources()[0].Definitions) != 1 {
		t.Fatal("active bundle did not survive restart")
	}
	if restored.Advertise(live.Resources())[0].Enabled {
		t.Fatal("restored pipelines scheduled before ComfyUI verification")
	}
	probe, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	restored.CheckRestored(probe)
	restored.wg.Wait()
	if !restored.Advertise(live.Resources())[0].Enabled {
		t.Fatal("restored pipelines still disabled")
	}
	control.Activate = ""
	control.Pull.ID = "retry"
	restored.Advance(t.Context(), &control, "host", "token")
	restored.wg.Wait()
	if s := restored.Status().Status; s.Reused != 14 || downloads.Load() != 1 || requests.Load() != 2 {
		t.Fatal(s, requests.Load())
	}
	// Existing files are never overwritten; a failed attempt keeps the old worker.
	put(base.Sync.Root, name, "keep this local file")
	control.Activate = "retry"
	if restored.Advance(t.Context(), &control, "host", "token") != nil || restored.Status().Status.State != "failed" {
		t.Fatal("installed a model changed during drain")
	}
	control.Activate = ""
	control.Pull.ID = "other"
	restored.Advance(t.Context(), &control, "host", "token")
	restored.wg.Wait()
	got, _ := os.ReadFile(filepath.Join(base.Sync.Root, name))
	if string(got) != "keep this local file" || restored.Status().Status.State != "failed" || len(restored.Resources()[0].Definitions) != 1 {
		t.Fatal(restored.Status().Status)
	}
	bad := manifest
	bad.Version = "2"
	bad.Revision = bad.ID()
	if dest.trusted("src", bad) || dest.trusted("other", manifest) {
		t.Fatal("accepted untrusted manifest")
	}
	sender.Advance(t.Context(), nil, "", "")
	if _, ok := sender.authorized(sender.proof(ticket, "src", "dest", file.SHA256, now.Unix()/60), file.SHA256, now); ok {
		t.Fatal("revoked grant accepted")
	}
}

func TestCorruptTransferAndCancellation(t *testing.T) {
	t.Setenv("TEST_PEER_KEY", strings.Repeat("b", 32))
	m := manager(t, "dest", resource.Resource{ID: "gpu", Enabled: true, Sync: &resource.Sync{Root: t.TempDir(), KeyEnv: "TEST_PEER_KEY"}})
	m.inventory.Status = &bundle.Status{}
	f := bundle.File{Path: "models/vae/test.safetensors", Size: 4, SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte("good")))}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Range", "bytes 0-3/4")
		w.Header().Set("Content-Length", "4")
		w.WriteHeader(206)
		fmt.Fprint(w, "oops")
	}))
	defer srv.Close()
	tr := transfer{m, &bundle.Pull{Endpoint: srv.URL}, srv.Client()}
	if err := tr.stage(t.Context(), f); err == nil {
		t.Fatal("accepted bad digest")
	}
	if _, err := m.root.Stat(filepath.Join(m.dir, f.SHA256+".part")); !os.IsNotExist(err) {
		t.Fatal("corrupt partial retained")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := tr.stage(ctx, f); err == nil {
		t.Fatal("ignored cancellation")
	}
	if _, err := m.root.Stat(f.Path); !os.IsNotExist(err) {
		t.Fatal("partial became visible")
	}
}
