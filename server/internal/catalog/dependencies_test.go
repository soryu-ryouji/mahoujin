package catalog

import (
	"context"
	"crypto/sha256"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestRejectInvalidDependencies(t *testing.T) {
	t.Setenv("TEST_KEY", strings.Repeat("k", 32))
	for _, tc := range []struct{ deps, want string }{
		{"'missing'", "未定义"}, {"'base','base'", "重复"}, {"'root'", "root → root"}, {"'child'", "root → child → root"},
	} {
		dir := t.TempDir()
		path := filepath.Join(dir, "runtime.toml")
		raw := fmt.Sprintf(`key_env='TEST_KEY'
[[runtime.comfyui.entries]]
name='root'
version='1'
depends_on=[%s]
[[runtime.comfyui.entries]]
name='child'
version='1'
depends_on=['root']
[[runtime.comfyui.assets]]
name='base'
version='1'
[[runtime.comfyui.assets.files]]
path='models/vae/base.safetensors'
url='https://huggingface.co/demo/test/resolve/main/base.safetensors'
sha256='%s'
`, tc.deps, strings.Repeat("a", 64))
		if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(path); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s: %v", tc.deps, err)
		}
	}
}

func TestDependencyClosure(t *testing.T) {
	t.Setenv("TEST_KEY", strings.Repeat("k", 32))
	dir := t.TempDir()
	const content = "model bytes"
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(content)))
	load := func(version string) *Catalog {
		t.Helper()
		path := filepath.Join(dir, "runtime.toml")
		raw := fmt.Sprintf(`key_env='TEST_KEY'
[[runtime.comfyui.entries]]
name='all'
version='1'
depends_on=['left','right']
[[runtime.comfyui.assets]]
name='left'
version='1'
depends_on=['base']
[[runtime.comfyui.assets.files]]
path='models/vae/left.gguf'
url='https://huggingface.co/demo/test/resolve/main/left.gguf'
sha256='%s'
[[runtime.comfyui.entries]]
name='right'
version='1'
depends_on=['base']
[[runtime.comfyui.assets]]
name='base'
version='%s'
[[runtime.comfyui.assets.files]]
path='models/vae/base.gguf'
url='https://huggingface.co/demo/test/resolve/main/base.gguf'
sha256='%s'
`, digest, version, digest)
		if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		c, err := Load(path)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	c := load("v1")
	log := slog.New(slog.DiscardHandler)
	// An unreadable cache entry leaves every dependent pending, without network access.
	p := filepath.Join(c.dir, "models/vae/base.gguf")
	if err := os.Mkdir(p, 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan struct{})
	go func() { defer close(done); c.Run(ctx, log) }()
	for i := 0; ; i++ {
		state := c.Snapshot()
		if strings.Contains(strings.Join(state.Pending, " "), "all：等待依赖") {
			break
		}
		if len(state.Offers) > 0 || i == 200 {
			t.Fatal(state)
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	<-done
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	c.Run(t.Context(), log)
	rootID := func(c *Catalog) string {
		t.Helper()
		for _, m := range c.Snapshot().Offers {
			if m.Name == "all" {
				return m.Revision
			}
		}
		t.Fatal("missing root bundle")
		return ""
	}
	roots := []string{rootID(c)}
	packs, err := c.Select(roots)
	if err != nil {
		t.Fatal(err)
	}
	var names, ids []string
	for _, m := range packs {
		if !m.Valid() {
			t.Fatal(m)
		}
		for _, id := range m.DependsOn {
			if !slices.Contains(ids, id) {
				t.Fatal("unsatisfied dependency", m)
			}
		}
		names = append(names, m.Name)
		ids = append(ids, m.Revision)
	}
	if !slices.Equal(names, []string{"base", "left", "right", "all"}) {
		t.Fatal(names)
	}
	for _, selection := range [][]string{ids, {ids[3], ids[0]}, {ids[1], ids[3]}} {
		got, err := c.Select(selection)
		if err != nil || len(got) != len(ids) {
			t.Fatal(got, err)
		}
	}
	if _, err = c.Select([]string{ids[0], ids[0]}); err == nil {
		t.Fatal("duplicate root")
	}
	next := load("v2")
	next.Run(t.Context(), log)
	if _, err = next.Select(roots); err == nil {
		t.Fatal("changed transitive dependency did not invalidate root")
	}
	if rootID(next) == roots[0] {
		t.Fatal("parent ID not pinned")
	}
}
