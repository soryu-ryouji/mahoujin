package main

import (
	"log/slog"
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
	if len(file.Token) != 64 || len(file.ClientToken) != 64 || file.Token == file.ClientToken || file.RuntimeFile != "" {
		t.Fatal("monitor config needs independent random tokens and no catalog")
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
	next, err := config.Load(path)
	if err != nil || next.Token == file.Token || next.ClientToken == file.ClientToken {
		t.Fatal("new configs must get fresh tokens", err)
	}
}

func TestInitComfyUIDeployment(t *testing.T) {
	for _, key := range []string{"MAHOUJIN_ADDR", "MAHOUJIN_ADMIN_TOKEN", "MAHOUJIN_CLIENT_TOKEN", "MAHOUJIN_DATA_DIR", "MAHOUJIN_DATABASE"} {
		t.Setenv(key, "")
	}
	dir := t.TempDir()
	if err := runInitConfig([]string{"--comfyui", dir}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, defaultConfigName)
	opts, err := parseCommandOptions([]string{"--config", path, "--check-config"})
	if err != nil || !opts.checkConfig || opts.token == "" || opts.clientToken == "" || opts.token == opts.clientToken ||
		opts.address != "0.0.0.0:8080" || opts.runtimeFile != filepath.Join(dir, "runtime.toml") {
		t.Fatal("invalid deployment options", err)
	}
	if err := run(slog.Default(), opts); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"data", "assets/comfyui/models", "assets/comfyui/runtimes", "assets/comfyui/plugins"} {
		if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Fatal("check-config wrote to disk", name)
		}
	}
	if err := runInitConfig([]string{"--comfyui", "--force", dir}); err == nil {
		t.Fatal("force should not overwrite a deployment")
	}
	if _, err := os.Stat(filepath.Join(dir, "secrets")); !os.IsNotExist(err) {
		t.Fatal("init must not create synchronization secrets")
	}
}

func TestCheckConfigRejectsSharedTokenAfterOverrides(t *testing.T) {
	dir := t.TempDir()
	if err := runInitConfig([]string{dir}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MAHOUJIN_ADMIN_TOKEN", "same-secret")
	opts, err := parseCommandOptions([]string{"--config", filepath.Join(dir, defaultConfigName), "--check-config", "--client-token", " same-secret "})
	if err != nil {
		t.Fatal(err)
	}
	if err := run(slog.Default(), opts); err == nil || !strings.Contains(err.Error(), "client_token") || strings.Contains(err.Error(), "same-secret") {
		t.Fatalf("expected rejection without exposing the token, got %v", err)
	}
}

func TestInitComfyUIProtectsExistingAssets(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "assets", "comfyui"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := runInitConfig([]string{"--comfyui", dir}); err == nil {
		t.Fatal("init must not reuse an existing assets directory")
	}
	for _, name := range []string{defaultConfigName, "runtime.toml"} {
		if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Fatalf("failed init left %s", name)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "assets", "comfyui")); err != nil {
		t.Fatal(err)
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
