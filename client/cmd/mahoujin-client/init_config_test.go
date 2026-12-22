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
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if file.Client != nil {
		t.Fatal("default template must not require a local policy")
	}
	for _, obsolete := range []string{"[[resources]]", "public_key", "key_env", "MAHOUJIN_SYNC_KEY"} {
		if strings.Contains(string(data), obsolete) {
			t.Fatalf("obsolete setting %q in template", obsolete)
		}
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
