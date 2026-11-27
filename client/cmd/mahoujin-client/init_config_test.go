package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mahoujin/client/internal/config"
)

func TestInitConfigCreatesLoadableFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "mahoujin-client.toml")
	if err := runInitConfig([]string{path}); err != nil {
		t.Fatal(err)
	}
	file, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if file.ServerURL != "http://127.0.0.1:8080" || !strings.Contains(file.Token, "替换") {
		t.Fatalf("generated config = %#v", file)
	}
	resources, err := file.NormalizeResources()
	if err != nil {
		t.Fatal(err)
	}
	if len(resources) != 1 || resources[0].Provider != "comfyui" || !resources[0].AutoPipelines {
		t.Fatalf("generated resources = %#v", resources)
	}

	if err := runInitConfig([]string{path}); err == nil {
		t.Fatal("init-config must refuse to overwrite an existing file")
	}
	if err := runInitConfig([]string{"--force", path}); err != nil {
		t.Fatalf("--force should overwrite: %v", err)
	}
}

func TestInitConfigAcceptsDirectory(t *testing.T) {
	directory := t.TempDir()
	if err := runInitConfig([]string{directory}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(directory, "mahoujin-client.toml")
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("directory target did not create %s: %v", path, err)
	}
}
