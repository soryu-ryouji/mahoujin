package bundle

import (
	"strings"
	"testing"
)

func TestSignedBundleDependencies(t *testing.T) {
	digest := strings.Repeat("a", 64)
	m := Manifest{Name: "group", Version: "1", Signature: digest, DependsOn: []string{digest}}
	m.Revision = m.ID()
	if !m.Valid() {
		t.Fatal("dependency-only group rejected")
	}
	m.DependsOn = []string{strings.Repeat("b", 64)}
	if m.Valid() {
		t.Fatal("dependency substitution did not invalidate id")
	}
	for _, deps := range [][]string{nil, {"name"}, {digest, digest}} {
		m.DependsOn = deps
		m.Revision = m.ID()
		if m.Valid() {
			t.Fatal("invalid dependency list", deps)
		}
	}
	m.DependsOn = []string{digest}
	m.Pipelines = []File{{Path: "image", Size: 1, SHA256: digest}}
	m.Revision = m.ID()
	if !m.Valid() || (Inventory{Resource: "gpu", Offers: []Manifest{m}}).Valid() {
		t.Fatal("independent peer offered Server dependencies")
	}
}

func TestLANAndPathPolicy(t *testing.T) {
	for _, raw := range []string{"http://example.org:9100", "http://8.8.8.8:9100", "http://127.0.0.1:1/other", "https://user@10.0.0.1:2", "http://169.254.169.254:80", "http://192.168.0.3:99999", "http://10.0.0.1:9?foo=bar"} {
		if LAN(raw) {
			t.Errorf("invalid peer %s", raw)
		}
	}
	for _, raw := range []string{"http://192.168.1.1:9100", "https://[fd00::1]:9999", "http://100.64.0.2:9100"} {
		if !LAN(raw) {
			t.Error(raw)
		}
	}
	for _, p := range []string{"models/../client.toml", "/models/vae/a.gguf", "input/a.png", "input/shared/../../private.png", "models/vae/evil.py", "models/vae/evil.ckpt", "models/vae/.hidden.gguf", "input/shared/evil.png:other.png", `models/vae/..\a.gguf`, "custom_nodes/run.py", "output/shared/file.png", "models/vae/a./evil.gguf"} {
		if ValidPath(p) {
			t.Errorf("accepted %q", p)
		}
	}
	for _, p := range []string{"models/diffusion_models/layer/model.gguf", "models/vae/model.safetensors", "input/shared/游戏素材/图像.png"} {
		if !ValidPath(p) {
			t.Error(p)
		}
	}
}
