package catalog

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mahoujin/contracts/bundle"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestCatalogExampleAndOrigins(t *testing.T) {
	t.Setenv("MAHOUJIN_SYNC_KEY", strings.Repeat("k", 32))
	c, err := Load("../../../client/examples/comfyui/server-catalog.toml", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if len(c.cfg.Bundles) != 4 || len(c.pipelines) != 4 {
		t.Fatal("missing example packs")
	}
	list, err := os.ReadFile("../../../client/examples/comfyui/models.sha256")
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, b := range c.cfg.Bundles {
		for _, s := range b.Files {
			if !bundle.RuntimePath(s.Path) {
				n++
				if !strings.Contains(string(list), s.SHA256+" *"+strings.TrimPrefix(s.Path, "models/")) {
					t.Fatal(s.Path)
				}
			}
		}
	}
	if n != 10 {
		t.Fatal(n)
	}
	for _, u := range []string{"http://github.com/org/repo/archive/a.zip", "https://github.com/repo", "https://user@huggingface.co/org/repo/resolve/main/model", "https://github.com.evil.example/org/repo/archive/a.zip", "https://127.0.0.1:80/file", "https://huggingface.co/org/repo/tree/main/dir"} {
		if _, err := upstream(u); err == nil {
			t.Fatal(u)
		}
	}
}

func TestCacheResumeAndAuthorization(t *testing.T) {
	root := t.TempDir()
	t.Setenv("TEST_KEY", strings.Repeat("s", 32))
	t.Setenv("HF_TOKEN", "private-upstream-value")
	const body = "model from HF"
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(body)))
	file := filepath.Join(root, "resources.toml")
	raw := fmt.Sprintf(`key_env='TEST_KEY'
[[targets]]
client_id='worker'
bundles=['demo']
[[bundles]]
name='demo'
version='v1'
[[bundles.files]]
path='models/vae/a.safetensors'
url='https://huggingface.co/org/repo/blob/main/a.safetensors'
sha256='%s'
token_env='HF_TOKEN'
[[bundles.files]]
path='models/vae/b.safetensors'
url='https://huggingface.co/org/repo/resolve/main/b.safetensors'
sha256='%s'
`, digest, digest)
	if err := os.WriteFile(file, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := Load(file, root)
	if err != nil {
		t.Fatal(err)
	}
	if c.Initial("worker") != nil {
		t.Fatal("uncached pack is visible")
	}
	if err = os.WriteFile(filepath.Join(c.dir, digest+".part"), []byte(body[:4]), 0600); err != nil {
		t.Fatal(err)
	}
	hits := 0
	c.http.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		hits++
		switch hits {
		case 1:
			if r.URL.Path != "/org/repo/resolve/main/a.safetensors" || r.Header.Get("Authorization") != "Bearer private-upstream-value" || r.Header.Get("Range") != "bytes=4-" {
				t.Fatal("incorrect HF download request")
			}
			return &http.Response{Request: r, StatusCode: 302, Header: http.Header{"Location": {"https://cas-bridge.xethub.hf.co/asset"}}, Body: http.NoBody}, nil
		case 2:
			if r.Header.Get("Authorization") != "" || r.Header.Get("Range") != "bytes=4-" {
				t.Fatal("credential leak or missing range")
			}
			return &http.Response{Request: r, StatusCode: 206, Header: http.Header{"Content-Range": {fmt.Sprintf("bytes 4-%d/%d", len(body)-1, len(body))}}, Body: io.NopCloser(strings.NewReader(body[4:]))}, nil
		default:
			t.Fatal("duplicate download")
		}
		return nil, nil
	})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	c.Run(ctx, slog.New(slog.DiscardHandler))
	state := c.Snapshot()
	ids := c.Initial("worker")
	if len(ids) != 1 || len(state.Offers) != 1 || !state.Offers[0].Valid() || !strings.EqualFold(ids[0], state.Offers[0].Revision) || hits != 2 {
		t.Fatal(state)
	}
	data, _ := json.Marshal(state)
	if strings.Contains(string(data), "https:") || strings.Contains(string(data), "private-upstream") {
		t.Fatal("sensitive catalog fields in response")
	}
	d := bundle.Deployment{Status: bundle.Status{ID: "plan"}, Request: bundle.Request{Target: "worker", Bundles: ids}}
	for _, valid := range []bool{false, true} {
		r := httptest.NewRequest("GET", "/", nil)
		r.Header.Set("Range", "bytes=1-3")
		if valid {
			r.Header.Set("X-Mahoujin-Proof", bundle.MAC(c.key, "server-blob-v1", "ticket", "plan", "worker", digest))
		}
		w := httptest.NewRecorder()
		c.Serve(w, r, d, "ticket", digest)
		if !valid && w.Code != 404 || valid && (w.Code != 206 || w.Body.String() != body[1:4]) {
			t.Fatalf("%d %s", w.Code, w.Body.String())
		}
	}
	if _, err = c.cache(ctx, c.cfg.Bundles[0].Files[0]); err != nil || hits != 2 {
		t.Fatal("cache not reused", err)
	}
}

func TestBadDownloadsNeverBecomeReady(t *testing.T) {
	c := &Catalog{dir: t.TempDir(), http: downloadClient()}
	s := source{URL: "https://github.com/org/repo/releases/download/v1/archive.zip", SHA256: strings.Repeat("a", 64)}
	for _, code := range []int{302, 200} {
		c.http.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
			if r.URL.Host != "github.com" {
				t.Fatal("redirect to non-CDN destination")
			}
			return &http.Response{Request: r, StatusCode: code, Header: http.Header{"Location": {"https://example.org/other"}}, Body: io.NopCloser(strings.NewReader("bad"))}, nil
		})
		if _, err := c.cache(t.Context(), s); err == nil {
			t.Fatal("accepted invalid response")
		}
		if _, err := os.Stat(filepath.Join(c.dir, s.SHA256)); !os.IsNotExist(err) {
			t.Fatal("published a corrupt file")
		}
	}
}
