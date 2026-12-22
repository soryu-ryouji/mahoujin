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
	for _, key := range []string{"MAHOUJIN_ADDR", "MAHOUJIN_API_TOKEN", "MAHOUJIN_CLIENT_TOKEN", "MAHOUJIN_SYNC_KEY", "MAHOUJIN_DATA_DIR", "MAHOUJIN_DATABASE"} {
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
	if _, err := os.Stat(filepath.Join(dir, "data", "mahoujin.db")); !os.IsNotExist(err) {
		t.Fatal("check-config must not open a database")
	}
	if err := runInitConfig([]string{"--comfyui", "--force", dir}); err == nil {
		t.Fatal("force should not overwrite a deployment")
	}
	if err := os.Remove(filepath.Join(dir, "secrets", "catalog.ed25519")); err != nil {
		t.Fatal(err)
	}
	if err := run(slog.Default(), opts); err == nil || !strings.Contains(err.Error(), "signing_key_file") {
		t.Fatal("check-config missed the missing signing key", err)
	}
}

func TestInitComfyUIProtectsExistingSecrets(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "secrets"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := runInitConfig([]string{"--comfyui", dir}); err == nil {
		t.Fatal("init must not reuse an existing secrets directory")
	}
	for _, name := range []string{defaultConfigName, "runtime.toml", "assets/comfyui"} {
		if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Fatalf("failed init left %s", name)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "secrets")); err != nil {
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
