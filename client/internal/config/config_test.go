package config

import (
	"crypto/ed25519"
	"encoding/base64"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"mahoujin/contracts/bundle"
)

func TestRejectLocalWorkload(t *testing.T) {
	for _, raw := range []string{
		"[[resources]]\nid='gpu'\nprovider='comfyui'\nbase_url='http://127.0.0.1:8188'",
		"[[resources]]\npipeline_files=['test.json']", "[client]\npipeline_files=['local']", "[client]\nstart_command=['run']",
		"[client]\nruntime_sha256='abc'", "[client.plugin_pins]\ndemo='abc'", "[client]\nbase_url='http://localhost'", "[client]\naccept_server=false", "[client]\nauto_pipelines=true", "[[client.bundles]]\nname='local'",
		"[agent]\nroot='old'", "[agent]",
	} {
		path := filepath.Join(t.TempDir(), "client.toml")
		if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(path); err == nil {
			t.Fatal("accepted local declaration", raw)
		}
	}
}

func TestClientDataLayout(t *testing.T) {
	t.Setenv("MAHOUJIN_SYNC_KEY", strings.Repeat("k", 32))
	t.Setenv("MAHOUJIN_SERVER_PUBLIC_KEY", "")
	dir := t.TempDir()
	path := filepath.Join(dir, "client.toml")
	for _, test := range []struct{ raw, want string }{
		{"", "assets/comfyui"},
		{"[client]", "assets/comfyui"},
		{"[client]\nroot='machine'", "machine/assets/comfyui"},
		{"[client]\ncomfyui_dir='existing'", "existing"},
	} {
		if err := os.WriteFile(path, []byte(test.raw), 0600); err != nil {
			t.Fatal(err)
		}
		f, err := Load(path)
		if err != nil {
			t.Fatal(err)
		}
		policy, err := f.Policy()
		if err != nil || policy == nil || policy.ComfyUIDir != filepath.Join(dir, test.want) {
			t.Fatalf("%s: unexpected client data layout %#v: %v", test.raw, policy, err)
		}
	}
}

func TestClientWithoutResourceFile(t *testing.T) {
	t.Setenv("MAHOUJIN_SYNC_KEY", "")
	t.Setenv("MAHOUJIN_SERVER_PUBLIC_KEY", "")
	f := File{dir: t.TempDir()}
	if a, err := f.Policy(); err != nil || a != nil {
		t.Fatal(a, err)
	}
	t.Setenv("MAHOUJIN_SYNC_KEY", strings.Repeat("s", 32))
	a, err := f.Policy()
	if err != nil || a.Root != f.dir || a.ComfyUIDir != filepath.Join(f.dir, "assets", "comfyui") {
		t.Fatal(a, err)
	}
	p := bundle.DefaultProfile()
	p.ID = "from-server"
	p.Port = 9210
	p.AllowUpload = false
	p.Kinds = []string{"audio"}
	p.Portable = "runtimes/portable.7z"
	p.RuntimeSHA256 = strings.Repeat("a", 64)
	b := bundle.Bootstrap{Profile: p}
	nonce := strings.Repeat("e", 64)
	b.Proof = b.Sign([]byte(os.Getenv(a.KeyEnv)), "a", nonce)
	r, err := a.Resource(b, "a", nonce)
	if err != nil || r.ID != "from-server" || r.BaseURL != "http://127.0.0.1:9210" || *r.AllowFileUpload || r.Kinds[0] != "audio" || len(r.Definitions) != 0 || r.Start != nil || r.Sync.PluginPython != "" {
		t.Fatal(r, err)
	}
}

func TestSignedServerBootstrap(t *testing.T) {
	t.Setenv("MAHOUJIN_SYNC_KEY", strings.Repeat("x", 32))
	pub, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("MAHOUJIN_SERVER_PUBLIC_KEY", base64.StdEncoding.EncodeToString(pub))
	f, err := Load("../../mahoujin-client.example.toml")
	if err != nil {
		t.Fatal(err)
	}
	a, err := f.Policy()
	if err != nil {
		t.Fatal(err)
	}
	p := bundle.DefaultProfile()
	p.Portable = "runtimes/comfyui-0.37.0.7z"
	p.RuntimeSHA256 = strings.Repeat("c", 64)
	p.PluginPins = bundle.PluginPins{"plugins/test/plugin.zip": strings.Repeat("d", 64)}
	nonce := strings.Repeat("f", 64)
	key := []byte(os.Getenv(a.KeyEnv))
	b := bundle.Bootstrap{Profile: p}
	b.Proof = b.Sign(key, "gpu", nonce)
	if _, err := a.Resource(b, "gpu", nonce); err == nil {
		t.Fatal("accepted unsigned code")
	}
	b.Signature = bundle.SignProof(private, b.Proof)
	r, err := a.Resource(b, "gpu", nonce)
	if err != nil || r.Start == nil || r.Sync == nil || !r.Sync.TrustedCode || r.Sync.ShareCache || len(r.Sync.PluginPins) != 1 {
		t.Fatal(r, err)
	}
	b.Profile.Port++
	b.Proof = b.Sign(key, "gpu", nonce)
	if _, err := a.Resource(b, "gpu", nonce); err == nil {
		t.Fatal("peer substituted a launch profile")
	}
	if r.Sync.Root != a.ComfyUIDir {
		t.Fatal("download and runtime roots differ", r.Sync.Root)
	}
	want := filepath.Join(a.ComfyUIDir, "runtimes", "comfyui-0.37.0", "ComfyUI_windows_portable", "python_embeded", "python.exe")
	if r.Start.Command[0] != want || !slices.Contains(r.Start.Command, a.ComfyUIDir) {
		t.Fatal(r.Start)
	}
	for _, bad := range []string{"runtimes/../../other.7z", "runtimes/dir/file.zip", "file.exe", "/bin/bash"} {
		p.Portable = bad
		if p.Valid() {
			t.Fatal("unsafe launcher", bad)
		}
	}
	t.Setenv("MAHOUJIN_SERVER_PUBLIC_KEY", "")
	for _, bad := range []Client{{PluginPython: "shell.exe"}, {PluginPython: "python -m pip"}, {ServerPublicKey: "bad"}, {AcceptFrom: []string{"../other"}}} {
		if _, err := (File{Client: &bad}).Policy(); err == nil {
			t.Fatal(bad)
		}
	}
}
