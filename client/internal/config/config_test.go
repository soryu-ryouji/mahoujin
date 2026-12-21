package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPipelineFilesRelativeToConfig(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "client.toml")
	if err := os.WriteFile(path, []byte(`[[resources]]
id = "images"
provider = "comfyui"
base_url = "http://localhost:8188"
pipeline_files = ["sketch.json"]`), 0600); err != nil {
		t.Fatal(err)
	}
	f, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.NormalizeResources(); err == nil {
		t.Fatal("missing file must not withdraw catalog")
	}
	if err := os.WriteFile(filepath.Join(dir, "sketch.json"), []byte(`{"name":"sketch","kind":"image","provider":"comfyui","description":"输入 prompt","config":{}}`), 0600); err != nil {
		t.Fatal(err)
	}
	rs, err := f.NormalizeResources()
	if err != nil || len(rs) != 1 || rs[0].AutoPipelines || len(rs[0].Definitions) != 1 || rs[0].Definitions[0].Name != "sketch" {
		t.Fatal(rs, err)
	}
	f.Resources[0].PipelineFiles = []string{"sketch.json", "sketch.json"}
	if _, err = f.NormalizeResources(); err == nil {
		t.Fatal("duplicate publishing modes accepted")
	}
}

func TestDiscoveryDefault(t *testing.T) {
	for _, tc := range []struct {
		files []string
		auto  *bool
		want  bool
	}{{nil, nil, true}, {[]string{}, nil, false}, {[]string{}, boolPointer(true), true}, {nil, boolPointer(false), false}} {
		f := File{Resources: []Resource{{ID: "images", Provider: "comfyui", BaseURL: "http://localhost", PipelineFiles: tc.files, AutoPipelines: tc.auto}}}
		rs, err := f.NormalizeResources()
		if err != nil || rs[0].AutoPipelines != tc.want {
			t.Fatal(tc, rs, err)
		}
	}
}

func TestStartCommandPaths(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "client.toml")
	if err := os.WriteFile(path, []byte(`[[resources]]
id = "portable"
provider = "comfyui"
base_url = "http://127.0.0.1:8188"
start_dir = "../Comfy UI"
start_command = ["./python_embeded/python.exe", "-s", "my script.py"]

[[resources]]
id = "local"
provider = "http-job"
base_url = "http://[::1]:9000/v1"
start_command = ["python", "app.py"]`), 0600); err != nil {
		t.Fatal(err)
	}
	f, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	rs, err := f.NormalizeResources()
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(dir, "..", "Comfy UI")
	if s := rs[0].Start; s == nil || s.Dir != want || s.Command[0] != filepath.Join(want, "python_embeded", "python.exe") || s.Command[2] != "my script.py" {
		t.Fatalf("relative start command = %#v", s)
	}
	if s := rs[1].Start; s == nil || s.Dir != dir || s.Command[0] != "python" {
		t.Fatalf("default directory and PATH lookup = %#v", s)
	}
}

func TestStartCommandValidation(t *testing.T) {
	for _, r := range []Resource{
		{StartDir: "dir"}, {StartCommand: []string{}}, {StartCommand: []string{" "}},
		{StartCommand: []string{"python", "\x00"}},
		{StartCommand: []string{"python"}, BaseURL: "https://example.com"},
		{StartCommand: []string{"python"}, BaseURL: "http://127.0.0.1:0"},
	} {
		r.ID, r.Provider = "images", "comfyui"
		if r.BaseURL == "" {
			r.BaseURL = "http://localhost:8188"
		}
		if _, err := (File{Resources: []Resource{r}}).NormalizeResources(); err == nil {
			t.Errorf("accepted invalid launch: %+v", r)
		}
	}
	f := File{Resources: []Resource{
		{ID: "a", Provider: "comfyui", BaseURL: "http://localhost:8188", StartCommand: []string{"python"}},
		{ID: "b", Provider: "comfyui", BaseURL: "http://127.0.0.1:8188/v1", StartCommand: []string{"python"}},
	}}
	if _, err := f.NormalizeResources(); err == nil {
		t.Fatal("multiple launchers on the same port")
	}
}

func TestServerBootstrapExample(t *testing.T) {
	f, err := Load("../../examples/comfyui/server-target.toml")
	if err != nil {
		t.Fatal(err)
	}
	rs, err := f.NormalizeResources()
	if err != nil {
		t.Fatal(err)
	}
	s := rs[0].Sync
	if s == nil || !s.AcceptServer || s.ShareCache || len(s.AcceptFrom) != 0 || rs[0].Start == nil || rs[0].AutoPipelines {
		t.Fatal("not a standalone first install")
	}
	if len(s.PluginPins) != 3 || !filepath.IsAbs(s.PluginPython) || filepath.Base(s.PluginPython) != "python.exe" {
		t.Fatal("missing portable plugin configuration")
	}
	python := f.Resources[0].Sync.PluginPython
	for _, bad := range []string{"", "shell.exe", "python -m pip"} {
		f.Resources[0].Sync.PluginPython = bad
		if _, err = f.NormalizeResources(); err == nil {
			t.Errorf("unsafe Python path %q", bad)
		}
	}
	f.Resources[0].Sync.PluginPython = python
	f.Resources[0].Sync.RuntimeSHA256 = "not-a-digest"
	if _, err = f.NormalizeResources(); err == nil {
		t.Fatal("invalid runtime pin accepted")
	}
}

func TestLANExampleAndSyncPolicy(t *testing.T) {
	f, err := Load("../../examples/comfyui/lan-source.toml")
	if err != nil {
		t.Fatal(err)
	}
	rs, err := f.NormalizeResources()
	if err != nil {
		t.Fatal(err)
	}
	if len(rs) != 1 || len(rs[0].Definitions) != 4 || rs[0].Sync == nil || len(rs[0].Sync.Bundles) != 3 || !filepath.IsAbs(rs[0].Sync.Root) {
		t.Fatal("example not ready for LAN sharing")
	}
	for _, mutate := range []func(*Resource){
		func(r *Resource) { r.BaseURL = "http://10.0.0.1:8188" },
		func(r *Resource) { r.AutoPipelines = boolPointer(true) },
		func(r *Resource) { r.ComfyKeyEnv = "secret" },
		func(r *Resource) { r.Sync.Bundles[0].Pipelines = []string{"unpublished"} },
		func(r *Resource) { r.Sync.Bundles[0].Files = []string{"input/private.png"} },
		func(r *Resource) { r.Sync.AcceptFrom = []string{"../other"} },
	} {
		f, err := Load("../../examples/comfyui/lan-source.toml")
		if err != nil {
			t.Fatal(err)
		}
		mutate(&f.Resources[0])
		if _, err = f.NormalizeResources(); err == nil {
			t.Error("accepted unsafe sync configuration")
		}
	}
}

func TestRejectMalformedProvider(t *testing.T) {
	file := File{Resources: []Resource{{ID: "old", Provider: "bad provider", BaseURL: "http://localhost:8188"}}}
	if _, err := file.NormalizeResources(); err == nil {
		t.Fatal("unsupported provider should not be proxied")
	}
}

func boolPointer(value bool) *bool {
	return &value
}
