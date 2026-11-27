package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mahoujin/server/internal/config"
)

func TestInitConfigCreatesLoadableFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "mahoujin.toml")
	if err := runInitConfig([]string{path}); err != nil {
		t.Fatal(err)
	}
	file, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if file.Host == nil || *file.Host != "127.0.0.1" || file.Port == nil || *file.Port != 8080 {
		t.Fatalf("generated config = %#v", file)
	}
	if !strings.Contains(file.Token, "替换") || !strings.Contains(file.ClientToken, "替换") {
		t.Fatalf("generated config must keep token placeholders: %#v", file)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "init-config") {
		t.Fatalf("generated config is missing the header:\n%s", data)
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
	path := filepath.Join(directory, "mahoujin.toml")
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("directory target did not create %s: %v", path, err)
	}
	if err := runInitConfig([]string{directory + string(os.PathSeparator)}); err == nil {
		t.Fatal("trailing separator must resolve to the same existing file")
	}
}
