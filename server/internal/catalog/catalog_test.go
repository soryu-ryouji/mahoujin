package catalog

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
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
	"mahoujin/server/deploy"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func loadDeployment(t *testing.T) (*Catalog, string) {
	t.Helper()
	t.Setenv("MAHOUJIN_SYNC_KEY", "")
	dir := t.TempDir()
	if err := deploy.Init(filepath.Join(dir, "mahoujin.toml"), true, false); err != nil {
		t.Fatal(err)
	}
	c, err := Load(filepath.Join(dir, "runtime.toml"))
	if err != nil {
		t.Fatal(err)
	}
	return c, dir
}

func TestDeploymentKeys(t *testing.T) {
	c, dir := loadDeployment(t)
	keyFile := filepath.Join(dir, "secrets", "sync.key")
	key, err := os.ReadFile(keyFile)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := os.ReadFile(filepath.Join(dir, "secrets", "catalog.pub"))
	if err != nil {
		t.Fatal(err)
	}
	pub, err := base64.StdEncoding.DecodeString(string(encoded))
	nonce := strings.Repeat("f", 64)
	boot := c.Bootstrap("target", nonce, bundle.Deployment{})
	if err != nil || !c.SignsCode() || !boot.Verify(key, "target", nonce, pub) {
		t.Fatal("generated Client credentials did not verify the Server bootstrap")
	}
	file := filepath.Join(dir, "runtime.toml")
	if _, err := Load(file, string(key)); err == nil {
		t.Fatal("accepted token reuse in key_file")
	}
	if err := os.Remove(keyFile); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(file); err == nil || !strings.Contains(err.Error(), "key_file") {
		t.Fatal("missing sync key was not reported", err)
	}
	override := strings.Repeat("x", 32)
	t.Setenv("MAHOUJIN_SYNC_KEY", override)
	c, err = Load(file)
	if err != nil || string(c.key) != override {
		t.Fatal("environment must take precedence over key_file", err)
	}
}

func TestDeploymentCatalogAndOrigins(t *testing.T) {
	c, dir := loadDeployment(t)
	if len(c.cfg.bundles) != 16 || len(c.pipelines) != 4 {
		t.Fatal("missing deployment packs")
	}
	pins := c.Profile().PluginPins
	if c.Profile().Portable == "" || !bundle.Digest.MatchString(c.Profile().RuntimeSHA256) {
		t.Fatal("missing portable authorization")
	}
	if !pins.Valid() || len(pins) != 3 {
		t.Fatal("missing deployment pins")
	}
	var plugins int
	for _, m := range c.templates {
		if !pins.Allows(m) {
			t.Fatalf("derived catalog hashes do not match %s", m.Name)
		}
		for _, f := range m.Files {
			if bundle.RuntimePath(f.Path) && (f.Path != c.Profile().Portable || f.SHA256 != c.Profile().RuntimeSHA256) {
				t.Fatal("portable profile mismatch")
			}
		}
		plugins += len(m.Plugins())
	}
	if plugins != len(pins) {
		t.Fatal("unmatched plugin pins")
	}

	assets := filepath.Join(dir, "assets", "comfyui")
	if c.dir != assets {
		t.Fatalf("unexpected runtime asset root: %s", c.dir)
	}
	for _, dir := range []string{"runtimes", "plugins/ComfyUI-GGUF", "models/checkpoints", "models/vae", "models/diffusion_models"} {
		if fi, err := os.Stat(filepath.Join(assets, dir)); err != nil || !fi.IsDir() {
			t.Fatalf("missing asset directory %s: %v", dir, err)
		}
	}
	if _, err := os.Stat(filepath.Join(assets, "downloads")); !os.IsNotExist(err) {
		t.Fatal("unexpected separate cache directory")
	}
	list, err := os.ReadFile(filepath.Join(assets, "models.sha256"))
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, b := range c.cfg.bundles {
		for _, s := range b.Files {
			if strings.HasPrefix(s.Path, "models/") {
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

func TestDeploymentPipelineSelections(t *testing.T) {
	c, _ := loadDeployment(t)
	if len(c.Snapshot().PipelineDescriptions) != 0 {
		t.Fatal("pending pipeline exposed")
	}
	// The signed templates already pin the full graph with placeholder file
	// sizes. Exercise the real selection path without downloading weights.
	for _, m := range c.templates {
		c.ready[m.Name] = m
		if len(m.Pipelines) > 0 && (len(m.Files) != 0 || len(m.Pipelines) != 1) {
			t.Fatal("expected one standalone pipeline", m.Name)
		}
	}
	snapshot := c.Snapshot()
	body, err := json.Marshal(snapshot)
	if err != nil || len(snapshot.PipelineDescriptions) != 4 || len(snapshot.PipelineAliases) != 4 ||
		strings.Contains(string(body), `"workflow"`) || strings.Contains(string(body), "https://") {
		t.Fatal("catalog should expose descriptions, not upstream URLs or workflows", err)
	}
	selectPacks := func(root string, wantNames string, files int, pipelines string) {
		t.Helper()
		packs, err := c.Select([]string{c.ready[root].Revision})
		if err != nil {
			t.Fatal(root, err)
		}
		var names, paths []string
		var n int
		for _, m := range packs {
			names = append(names, m.Name)
			n += len(m.Files)
			for _, p := range m.Pipelines {
				paths = append(paths, p.Path)
				if snapshot.PipelineDescriptions[p.SHA256] == "" {
					t.Fatal("missing description", p.Path)
				}
				if snapshot.PipelineAliases[p.SHA256] == "" {
					t.Fatal("missing alias", p.Path)
				}
			}
		}
		if strings.Join(names, " ") != wantNames || n != files || strings.Join(paths, " ") != pipelines {
			t.Fatal(root, names, n, paths)
		}
	}
	const game = "comfyui-trellis2-game-3d"
	const detail = "comfyui-trellis2-image-to-3d"
	const qwen = "comfyui-qwen-image-2-1-t2i-gguf-prompt"
	const audio = "comfyui-stable-audio-sfx"
	for _, tc := range []struct {
		name, models, pipeline string
		count                  int
	}{
		{"trellis2-game", "trellis2-models", game, 5},
		{"trellis2-detail", "trellis2-models", detail, 5},
		{"qwen-image-2.1", "qwen-image-2.1-models", qwen, 3},
		{"stable-audio", "stable-audio-models", audio, 2},
	} {
		base := tc.models + " " + tc.name
		selectPacks(tc.models, tc.models, tc.count, "")
		selectPacks(tc.name, base, tc.count, tc.pipeline)
		prefix, extra := "comfyui-nvidia ", 1
		if tc.pipeline == qwen {
			prefix, extra = "comfyui-nvidia comfyui-gguf ", 4
		}
		selectPacks(tc.name+"-nvidia", prefix+base+" "+tc.name+"-nvidia", tc.count+extra, tc.pipeline)
	}
	const both = "trellis2-models trellis2-game trellis2-detail trellis2"
	selectPacks("trellis2", both, 5, game+" "+detail)
	selectPacks("trellis2-nvidia", "comfyui-nvidia "+both+" trellis2-nvidia", 6, game+" "+detail)
	selectPacks("all-nvidia", "comfyui-nvidia comfyui-gguf qwen-image-2.1-models qwen-image-2.1 qwen-image-2.1-nvidia "+
		"stable-audio-models stable-audio stable-audio-nvidia "+both+" trellis2-nvidia all-nvidia", 14, qwen+" "+audio+" "+game+" "+detail)
}

func TestRuntimeRejectsOldOrUnsupportedSettings(t *testing.T) {
	_, dir := loadDeployment(t)
	file := filepath.Join(dir, "runtime.toml")
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	for _, section := range []string{"[profile]", "[[assets]]", "[[entries]]", "[[pipelines]]", "[runtime.unknown]", "[runtime.comfyui.other]"} {
		if err := os.WriteFile(file, []byte(string(raw)+"\n"+section+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(file); err == nil || !strings.Contains(err.Error(), "未知字段") {
			t.Fatalf("expected unknown section %q, got %v", section, err)
		}
	}
}

func TestWheelOrigin(t *testing.T) {
	const file = "demo-1-py3-none-any.whl"
	const path = "plugins/demo/" + file
	const link = "https://files.pythonhosted.org/packages/ab/" + file
	for _, bad := range []source{
		{URL: link, Path: path, TokenEnv: "API_KEY"},
		{URL: link, Path: "plugins/demo/plugin.zip"},
		{URL: link, Path: "plugins/demo/other-1-py3-none-any.whl"},
		{URL: link + "?key=x", Path: path},
		{URL: "https://github.com/demo/example/archive/" + file, Path: path},
		{URL: "https://files.pythonhosted.org/packages/ab/src.tar.gz", Path: path},
	} {
		if _, err := bad.downloadURL(); err == nil {
			t.Fatalf("accepted %+v", bad)
		}
	}
	c := &Catalog{dir: t.TempDir(), http: downloadClient()}
	c.http.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() != link || r.Header.Get("Authorization") != "" {
			t.Fatal("wheel credentials or redirect")
		}
		return &http.Response{Request: r, StatusCode: 302, Header: http.Header{"Location": {"https://github.com/demo/test/archive/b.zip"}}, Body: http.NoBody}, nil
	})
	if _, err := c.cache(t.Context(), source{URL: link, Path: path, SHA256: strings.Repeat("a", 64)}); err == nil || !strings.Contains(err.Error(), "跳转") {
		t.Fatal(err)
	}
}

func TestCacheResumeAndAuthorization(t *testing.T) {
	root := t.TempDir()
	t.Setenv("TEST_KEY", strings.Repeat("s", 32))
	t.Setenv("HF_TOKEN", "private-upstream-value")
	const body = "model from HF"
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(body)))
	file := filepath.Join(root, "runtime.toml")
	raw := fmt.Sprintf(`key_env='TEST_KEY'
[[runtime.comfyui.assets]]
name='demo'
version='v1'
[[runtime.comfyui.assets.files]]
path='models/vae/a.safetensors'
url='https://huggingface.co/org/repo/blob/main/a.safetensors'
sha256='%s'
token_env='HF_TOKEN'
[[runtime.comfyui.assets.files]]
path='models/vae/b.safetensors'
url='https://huggingface.co/org/repo/resolve/main/b.safetensors'
sha256='%s'
`, digest, digest)
	if err := os.WriteFile(file, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := Load(file)
	if err != nil {
		t.Fatal(err)
	}
	if c.dir != filepath.Join(root, "assets", "comfyui") {
		t.Fatal("wrong cache root", c.dir)
	}
	if len(c.Snapshot().Offers) != 0 {
		t.Fatal("uncached pack is visible")
	}
	a := filepath.Join(c.dir, "models/vae/a.safetensors")
	b := filepath.Join(c.dir, "models/vae/b.safetensors")
	if err = os.WriteFile(a+".part", []byte(body[:4]), 0600); err != nil {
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
	if len(state.Offers) != 1 || !state.Offers[0].Valid() || hits != 2 {
		t.Fatal(state)
	}
	first, err := os.Stat(a)
	if err != nil {
		t.Fatal(err)
	}
	second, err := os.Stat(b)
	if err != nil || !os.SameFile(first, second) {
		t.Fatal("equal digests should share storage under both manifest paths", err)
	}
	if _, err := os.Stat(a + ".part"); !os.IsNotExist(err) {
		t.Fatal("verified file still has a partial download")
	}
	ids := []string{state.Offers[0].Revision}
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
	if _, err = c.cache(ctx, c.cfg.bundles[0].Files[0]); err != nil || hits != 2 {
		t.Fatal("cache not reused", err)
	}
	// A different file of the same length must not be served under a signed digest.
	if err := os.Remove(a); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(a, []byte(strings.Repeat("x", len(body))), 0600); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Set("X-Mahoujin-Proof", bundle.MAC(c.key, "server-blob-v1", "ticket", "plan", "worker", digest))
	w := httptest.NewRecorder()
	c.Serve(w, r, d, "ticket", digest)
	if w.Code != http.StatusConflict {
		t.Fatalf("served replaced file: %d", w.Code)
	}
}

func TestBadDownloadsNeverBecomeReady(t *testing.T) {
	c := &Catalog{dir: t.TempDir(), http: downloadClient()}
	s := source{URL: "https://github.com/org/repo/releases/download/v1/archive.zip", Path: "runtimes/archive.zip", SHA256: strings.Repeat("a", 64)}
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
		for _, name := range []string{s.Path, s.Path + ".part"} {
			if _, err := os.Stat(filepath.Join(c.dir, name)); !os.IsNotExist(err) {
				t.Fatal("retained a corrupt file", name)
			}
		}
	}
}

func TestCatalogSigningAndProfileValidation(t *testing.T) {
	dir := t.TempDir()
	key := strings.Repeat("k", 32)
	t.Setenv("TEST_CATALOG_KEY", key)
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	seed := filepath.Join(dir, "private.key")
	if err := os.WriteFile(seed, priv.Seed(), 0600); err != nil {
		t.Fatal(err)
	}
	cfg := `key_env='TEST_CATALOG_KEY'
signing_key_file='private.key'
[runtime.comfyui]
portable='runtimes/test.zip'
[[runtime.comfyui.assets]]
name='runtime'
version='1'
[[runtime.comfyui.assets.files]]
url='https://github.com/org/repo/releases/download/test/portable.zip'
path='runtimes/test.zip'
sha256='` + strings.Repeat("a", 64) + `'
`
	load := func(raw string) (*Catalog, error) {
		file := filepath.Join(dir, "runtime.toml")
		if err := os.WriteFile(file, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		return Load(file)
	}
	c, err := load(cfg)
	if err != nil {
		t.Fatal(err)
	}
	nonce := strings.Repeat("f", 64)
	boot := c.Bootstrap("target", nonce, bundle.Deployment{})
	if !c.Snapshot().SignsCode || !boot.Verify([]byte(key), "target", nonce, pub) || boot.Profile.RuntimeSHA256 != strings.Repeat("a", 64) {
		t.Fatal("bad signed profile")
	}
	m := c.templates[0]
	c.ready[m.Name] = m
	if _, err := c.Publications([]string{m.Revision}, false); err == nil {
		t.Fatal("untrusted executable activated")
	}
	if _, err := c.Publications([]string{m.Revision}, true); err != nil {
		t.Fatal(err)
	}
	if _, err := load(strings.Replace(cfg, "test.zip", "other.zip", 1)); err == nil {
		t.Fatal("mismatched runtime path")
	}
	if err := os.WriteFile(seed, []byte(key), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := load(cfg); err == nil {
		t.Fatal("accepted shared sync key as private key")
	}
}

func TestCatalogGroups(t *testing.T) {
	key := strings.Repeat("k", 32)
	t.Setenv("TEST_KEY", key)
	digest := strings.Repeat("a", 64)
	dir := t.TempDir()
	pipelineJSON := `{"name":"demo","description":"demo","kind":"image","provider":"comfyui","config":{"workflow":{"1":{"class_type":"test","inputs":{}}}}}`
	assets := filepath.Join(dir, "assets", "comfyui")
	if err := os.MkdirAll(assets, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(assets, "demo.json"), []byte(pipelineJSON), 0600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "runtime.toml")
	load := func(raw string) (*Catalog, error) {
		t.Helper()
		if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		return Load(path)
	}
	c, err := load(`key_env='TEST_KEY'
[runtime.comfyui]
portable='runtimes/runtime.zip'

[[runtime.comfyui.pipelines]]
name='demo'
version='1'
file='demo.json'
depends_on=['model']

[[runtime.comfyui.entries]]
name='starter'
version='1'
depends_on=['demo']

[[runtime.comfyui.assets]]
name='model'
version='1'
depends_on=['runtime']
[[runtime.comfyui.assets.files]]
url='https://huggingface.co/demo/repo/resolve/main/model.gguf'
path='models/vae/model.gguf'
sha256='` + digest + `'

[[runtime.comfyui.assets]]
name='runtime'
version='1'
[[runtime.comfyui.assets.files]]
url='https://github.com/demo/repo/releases/download/v1/runtime.zip'
path='runtimes/runtime.zip'
sha256='` + digest + `'
`)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.templates) != 4 {
		t.Fatal(len(c.templates))
	}
	for _, m := range c.templates {
		switch m.Name {
		case "demo":
			if len(m.Pipelines) != 1 || len(m.Files) != 0 || len(m.DependsOn) != 1 {
				t.Fatal("pipeline group leaked into another role", m)
			}
		case "starter":
			if len(m.Pipelines) != 0 || len(m.Files) != 0 || len(m.DependsOn) != 1 {
				t.Fatal("entry group should only depend on other bundles", m)
			}
		case "model", "runtime":
			if len(m.Pipelines) != 0 || len(m.Files) != 1 {
				t.Fatal("asset group should only contribute files", m)
			}
		default:
			t.Fatal("unexpected bundle", m.Name)
		}
	}

	for _, tc := range []struct{ name, raw, want string }{
		{"legacy bundles", `key_env='TEST_KEY'
[[bundles]]
name='old'
version='1'
[[bundles.files]]
url='https://huggingface.co/demo/repo/resolve/main/model.gguf'
path='models/vae/model.gguf'
sha256='` + digest + `'
`, "未知字段"},
		{"legacy pipeline_files", `key_env='TEST_KEY'
[[runtime.comfyui.pipelines]]
name='demo'
version='1'
pipeline_files=['demo.json']
`, "未知字段"},
		{"legacy resource table", `key_env='TEST_KEY'
[resource]
id='old'
`, "未知字段"},
		{"pipeline without file", `key_env='TEST_KEY'
[[runtime.comfyui.pipelines]]
name='demo'
version='1'
`, "需要 file"},
		{"entry without dependencies", `key_env='TEST_KEY'
[[runtime.comfyui.entries]]
name='starter'
version='1'
`, "depends_on"},
		{"asset without files", `key_env='TEST_KEY'
[[runtime.comfyui.assets]]
name='model'
version='1'
`, "assets.files"},
		{"entry with files", `key_env='TEST_KEY'
[[runtime.comfyui.entries]]
name='starter'
version='1'
depends_on=['model']
[[runtime.comfyui.entries.files]]
url='https://huggingface.co/demo/repo/resolve/main/model.gguf'
path='models/vae/model.gguf'
sha256='` + digest + `'
[[runtime.comfyui.assets]]
name='model'
version='1'
[[runtime.comfyui.assets.files]]
url='https://huggingface.co/demo/repo/resolve/main/model.gguf'
path='models/vae/model.gguf'
sha256='` + digest + `'
`, "未知字段"},
		{"duplicate name across groups", `key_env='TEST_KEY'
[[runtime.comfyui.entries]]
name='same'
version='1'
depends_on=['model']
[[runtime.comfyui.assets]]
name='same'
version='1'
[[runtime.comfyui.assets.files]]
url='https://huggingface.co/demo/repo/resolve/main/model.gguf'
path='models/vae/model.gguf'
sha256='` + digest + `'
`, "重复"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := load(tc.raw); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want error containing %q, got %v", tc.want, err)
			}
		})
	}
}
