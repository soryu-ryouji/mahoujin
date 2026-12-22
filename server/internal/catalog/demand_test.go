package catalog

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"mahoujin/contracts/bundle"
)

func demandCatalog(t *testing.T, dir, content string) *Catalog {
	t.Helper()
	path := filepath.Join(dir, "runtime.toml")
	config := fmt.Sprintf(`[[runtime.comfyui.entries]]
name='starter'
version='1'
depends_on=['base']
[[runtime.comfyui.assets]]
name='base'
version='1'
[[runtime.comfyui.assets.files]]
path='models/vae/base.gguf'
url='https://huggingface.co/demo/test/resolve/main/base.gguf'
sha256='%x'
[[runtime.comfyui.assets]]
name='unused'
version='1'
[[runtime.comfyui.assets.files]]
path='models/clip/other.gguf'
url='https://huggingface.co/demo/test/resolve/main/other.gguf'
sha256='%x'
`, sha256.Sum256([]byte(content)), sha256.Sum256([]byte("unused")))
	if err := os.WriteFile(path, []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func runCatalog(t *testing.T, c *Catalog) func() {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); c.Run(ctx, slog.New(slog.DiscardHandler)) }()
	stop := func() { cancel(); <-done }
	t.Cleanup(stop)
	return stop
}

func waitOffers(t *testing.T, c *Catalog, n int) State {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		state := c.Snapshot()
		if len(state.Offers) == n {
			return state
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out", state)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestOnDemandCacheAndPinnedRestore(t *testing.T) {
	const data = "model bytes"
	dir := t.TempDir()
	c := demandCatalog(t, dir, data)
	var requests atomic.Int32
	transport := roundTrip(func(r *http.Request) (*http.Response, error) {
		requests.Add(1)
		if !strings.HasSuffix(r.URL.Path, "/base.gguf") {
			t.Error("unexpected download", r.URL.Path)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(data)), ContentLength: int64(len(data))}, nil
	})
	c.http.Transport = transport
	state := c.Snapshot()
	if len(state.Uncached) != 3 || len(state.Offers) != 0 || len(state.Pending) != 0 {
		t.Fatal(state)
	}
	if _, err := os.Stat(c.dir); !os.IsNotExist(err) {
		t.Fatal("created cache on open", err)
	}
	ids := []string{state.Uncached[1].Revision}
	packs, err := c.Plan(ids)
	if err != nil || len(packs) != 2 || packs[0].Files[0].Size != 0 || !NeedsCache(packs) {
		t.Fatal(packs, err)
	}
	refs := c.CacheRefs(packs)
	if _, err := c.Select(refs); err == nil {
		t.Fatal("non-executable refs were accepted")
	}
	stop := runCatalog(t, c)
	c.Request("deploy", packs)
	state = waitOffers(t, c, 2)
	stop()
	if len(state.Uncached) != 1 || len(state.Pending) != 0 || requests.Load() != 1 {
		t.Fatal(state, requests.Load())
	}
	if _, err := os.Stat(filepath.Join(c.dir, "models/clip")); !os.IsNotExist(err) {
		t.Fatal("created unused parent", err)
	}
	resolved, err := c.Plan(refs)
	if err != nil || len(resolved) != 2 || NeedsCache(resolved) || !resolved[0].Valid() || !resolved[1].Valid() || !slices.Equal(resolved[1].DependsOn, []string{resolved[0].Revision}) {
		t.Fatal(resolved, err)
	}
	if _, err := c.Plan([]string{ids[0], resolved[1].Revision}); err == nil {
		t.Fatal("accepted duplicate provisional and ready IDs")
	}
	// A restart can rediscover all local files without an assignment.
	local := demandCatalog(t, dir, data)
	local.http.Transport = transport
	stop = runCatalog(t, local)
	waitOffers(t, local, 2)
	stop()
	if requests.Load() != 1 {
		t.Fatal("downloaded unassigned content")
	}
	if err := os.Remove(filepath.Join(c.dir, "models/vae/base.gguf")); err != nil {
		t.Fatal(err)
	}
	plans := map[string]bundle.Deployment{"node": {Request: bundle.Request{Target: "node"}, Resource: c.Profile().ID, ProfileID: c.Profile().Digest(), AssignedRefs: refs, Status: bundle.Status{State: "complete"}}}
	restored := demandCatalog(t, dir, data)
	restored.http.Transport = transport
	restored.Restore(plans)
	stop = runCatalog(t, restored)
	waitOffers(t, restored, 2)
	stop()
	if requests.Load() != 2 {
		t.Fatal("did not repair missing assigned content")
	}
	changed := demandCatalog(t, dir, "new version")
	changed.Restore(plans)
	if _, err := changed.Plan(refs); err == nil || len(changed.Snapshot().Pending) > 0 {
		t.Fatal("silently retargeted old assignment")
	}
}

func TestCancelOnlyLastCacheOwner(t *testing.T) {
	c := demandCatalog(t, t.TempDir(), "model bytes")
	started, cancelled := make(chan struct{}, 1), make(chan struct{}, 1)
	c.http.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		started <- struct{}{}
		<-r.Context().Done()
		cancelled <- struct{}{}
		return nil, r.Context().Err()
	})
	packs, err := c.Plan([]string{c.Snapshot().Uncached[1].Revision})
	if err != nil {
		t.Fatal(err)
	}
	c.Request("first", packs)
	c.Request("second", packs)
	runCatalog(t, c)
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("no download")
	}
	c.Release("first")
	if len(c.Snapshot().Pending) != 2 {
		t.Fatal("removed shared download")
	}
	select {
	case <-cancelled:
		t.Fatal("interrupted shared download")
	default:
	}
	c.Release("second")
	select {
	case <-cancelled:
	case <-time.After(5 * time.Second):
		t.Fatal("did not cancel abandoned upstream request")
	}
	if len(c.Snapshot().Pending) != 0 {
		t.Fatal("left cancelled work queued")
	}
}
