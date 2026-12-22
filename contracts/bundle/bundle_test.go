package bundle

import (
	"strings"
	"testing"
)

func TestBundleDependencies(t *testing.T) {
	digest := strings.Repeat("a", 64)
	m := Manifest{Name: "group", Version: "1", DependsOn: []string{digest}}.WithRevision()
	// Existing SQLite assignments and active.json caches reference these v1 values.
	if m.Revision != "11bf735331a602806f7f8198db505e2cc6f5856271c8d416e34acd21c1f3cc21" || m.Checksum != "b3dbcf20c84188698dcb42410c8a0a16926481f3739ec4eba63edfe5c6aebe8e" {
		t.Fatal("v1 manifest format changed")
	}
	if !m.Valid() {
		t.Fatal("dependency-only group rejected")
	}
	m.DependsOn = []string{strings.Repeat("b", 64)}
	if m.Valid() {
		t.Fatal("dependency substitution did not invalidate id")
	}
	for _, deps := range [][]string{nil, {"name"}, {digest, digest}} {
		m.DependsOn = deps
		m = m.WithRevision()
		if m.Valid() {
			t.Fatal("invalid dependency list", deps)
		}
	}
	m.DependsOn = []string{digest}
	m.Pipelines = []File{{Path: "image", Size: 1, SHA256: digest}}
	m = m.WithRevision()
	if !m.Valid() {
		t.Fatal("pipeline bundle with dependencies rejected")
	}
}

func TestQwenTTSPathPolicy(t *testing.T) {
	const base = "models/qwen-tts/Qwen3-TTS-12Hz-1.7B-Base/"
	const tokenizer = "models/qwen-tts/Qwen3-TTS-Tokenizer-12Hz/"
	for _, p := range []string{base + "vocab.json", base + "merges.txt", base + "speech_tokenizer/config.json", tokenizer + "model.safetensors"} {
		if !ValidPath(p) {
			t.Errorf("rejected model file %s", p)
		}
	}
	for _, p := range []string{base + "__init__.py", base + "model.bin", base + "other.json", base + "nested/config.json", base + "speech_tokenizer/vocab.json", tokenizer + "merges.txt", "models/qwen-tts/unknown/config.json", "models/vae/config.json"} {
		if ValidPath(p) {
			t.Errorf("allowed unexpected file %s", p)
		}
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
