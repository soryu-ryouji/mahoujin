package main

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
)

func TestLegacyTokenIsNeverPromoted(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "mahoujin.toml")
	if err := os.WriteFile(configPath, []byte("host='0.0.0.0'\ntoken='legacy'\nclient_token='worker'\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MAHOUJIN_ADMIN_TOKEN", "")
	t.Setenv("MAHOUJIN_API_TOKEN", "legacy-env")
	t.Setenv("MAHOUJIN_CLIENT_TOKEN", "")
	t.Setenv("MAHOUJIN_DATA_DIR", "")
	opts, err := parseCommandOptions([]string{"--config", configPath, "--token", "legacy-cli", "--check-config"})
	if err != nil || opts.token != "" || opts.clientToken != "worker" {
		t.Fatal("unexpected credential mapping", err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	if err := run(log, opts); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(opts.dataDir); !os.IsNotExist(err) {
		t.Fatal("--check-config wrote data")
	}
	opts.checkConfig = false
	fresh, err := resolveAdminToken(log, opts, opts.dataDir, "")
	if err != nil || len(fresh) != 64 {
		t.Fatal("expected a fresh admin key", err)
	}
	again, err := resolveAdminToken(log, opts, opts.dataDir, "")
	if err != nil || again != fresh {
		t.Fatal("admin key rotated on restart", err)
	}
	if _, err := resolveAdminToken(log, opts, opts.dataDir, dir); err == nil {
		t.Fatal("admin key would be publicly served")
	}
	for _, token := range []string{"legacy", "legacy-env", "legacy-cli", "worker", "mj_personal"} {
		opts.token = token
		if _, err := resolveAdminToken(log, opts, opts.dataDir, ""); err == nil {
			t.Fatal("reused an untrusted credential")
		}
	}
}
