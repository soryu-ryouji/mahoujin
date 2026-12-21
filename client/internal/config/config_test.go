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

func TestRejectMalformedProvider(t *testing.T) {
	file := File{Resources: []Resource{{ID: "old", Provider: "bad provider", BaseURL: "http://localhost:8188"}}}
	if _, err := file.NormalizeResources(); err == nil {
		t.Fatal("unsupported provider should not be proxied")
	}
}

func boolPointer(value bool) *bool {
	return &value
}
