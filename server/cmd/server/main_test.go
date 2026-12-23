package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseCommandOptions(t *testing.T) {
	tests := []struct {
		name                   string
		environment            string
		environmentToken       string
		environmentClientToken string
		arguments              []string
		wantAddress            string
		wantToken              string
		wantClientToken        string
	}{
		{name: "default", wantAddress: "127.0.0.1:8080"},
		{name: "environment", environment: "0.0.0.0:9000", wantAddress: "0.0.0.0:9000"},
		{name: "flags", arguments: []string{"--host", "0.0.0.0", "--port", "9000"}, wantAddress: "0.0.0.0:9000"},
		{name: "host overrides environment", environment: "0.0.0.0:9000", arguments: []string{"--host", "localhost"}, wantAddress: "localhost:9000"},
		{name: "port overrides environment", environment: "0.0.0.0:9000", arguments: []string{"--port", "9001"}, wantAddress: "0.0.0.0:9001"},
		{name: "IPv6 environment", environment: "[::1]:9000", wantAddress: "[::1]:9000"},
		{name: "IPv6 flag", arguments: []string{"--host", "::1", "--port", "9000"}, wantAddress: "[::1]:9000"},
		{name: "token environment", environmentToken: "environment-secret", wantAddress: "127.0.0.1:8080", wantToken: "environment-secret"},
		{name: "token flag", arguments: []string{"--admin-token", "command-secret"}, wantAddress: "127.0.0.1:8080", wantToken: "command-secret"},
		{name: "token flag overrides environment", environmentToken: "environment-secret", arguments: []string{"--admin-token", "command-secret"}, wantAddress: "127.0.0.1:8080", wantToken: "command-secret"},
		{name: "empty token flag overrides environment", environmentToken: "environment-secret", arguments: []string{"--admin-token="}, wantAddress: "127.0.0.1:8080"},
		{name: "client token environment", environmentClientToken: "client-environment", wantAddress: "127.0.0.1:8080", wantClientToken: "client-environment"},
		{name: "client token flag", environmentClientToken: "client-environment", arguments: []string{"--client-token", "client-command"}, wantAddress: "127.0.0.1:8080", wantClientToken: "client-command"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv("MAHOUJIN_ADDR", test.environment)
			t.Setenv("MAHOUJIN_ADMIN_TOKEN", test.environmentToken)
			t.Setenv("MAHOUJIN_CLIENT_TOKEN", test.environmentClientToken)
			got, err := parseCommandOptions(test.arguments)
			if err != nil {
				t.Fatalf("parseCommandOptions() error = %v", err)
			}
			if got.address != test.wantAddress {
				t.Fatalf("parseCommandOptions() address = %q, want %q", got.address, test.wantAddress)
			}
			if got.token != test.wantToken {
				t.Fatalf("parseCommandOptions() token = %q, want %q", got.token, test.wantToken)
			}
			if got.clientToken != test.wantClientToken {
				t.Fatalf("parseCommandOptions() client token = %q, want %q", got.clientToken, test.wantClientToken)
			}
		})
	}
}

func TestLocalAccessURL(t *testing.T) {
	tests := []struct {
		name         string
		address      string
		wantURL      string
		wantWildcard bool
	}{
		{name: "IPv4 wildcard", address: "0.0.0.0:9060", wantURL: "http://localhost:9060", wantWildcard: true},
		{name: "IPv6 wildcard", address: "[::]:9060", wantURL: "http://localhost:9060", wantWildcard: true},
		{name: "empty host", address: ":9060", wantURL: "http://localhost:9060", wantWildcard: true},
		{name: "loopback", address: "127.0.0.1:9060", wantURL: "http://127.0.0.1:9060"},
		{name: "IPv6 loopback", address: "[::1]:9060", wantURL: "http://[::1]:9060"},
		{name: "LAN address", address: "192.168.1.10:9060", wantURL: "http://192.168.1.10:9060"},
		{name: "hostname", address: "mahoujin.local:9060", wantURL: "http://mahoujin.local:9060"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			gotURL, gotWildcard := localAccessURL(test.address)
			if gotURL != test.wantURL || gotWildcard != test.wantWildcard {
				t.Fatalf("localAccessURL() = (%q, %t), want (%q, %t)", gotURL, gotWildcard, test.wantURL, test.wantWildcard)
			}
		})
	}
}

func TestWebDirBesideExecutable(t *testing.T) {
	root := t.TempDir()
	executable := filepath.Join(root, "mahoujin.exe")
	webDir := filepath.Join(root, "web")
	if err := os.Mkdir(webDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := webDirBesideExecutable(executable); got != "" {
		t.Fatalf("webDirBesideExecutable() without index.html = %q, want empty", got)
	}
	if err := os.WriteFile(filepath.Join(webDir, "index.html"), []byte("<!doctype html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := webDirBesideExecutable(executable); got != webDir {
		t.Fatalf("webDirBesideExecutable() = %q, want %q", got, webDir)
	}
}

func TestParseCommandOptionsFromTOML(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mahoujin.toml")
	content := `host = "0.0.0.0"
port = 9090
admin_token = "config-admin"
client_token = "config-client"
data_dir = "./config-data"
database = "./config-data/custom.db"
web_dir = "./config-web"
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MAHOUJIN_CONFIG", path)
	t.Setenv("MAHOUJIN_ADDR", "")
	t.Setenv("MAHOUJIN_ADMIN_TOKEN", "")
	t.Setenv("MAHOUJIN_CLIENT_TOKEN", "")
	t.Setenv("MAHOUJIN_DATA_DIR", "")
	t.Setenv("MAHOUJIN_DATABASE", "")
	t.Setenv("MAHOUJIN_WEB_DIR", "")

	got, err := parseCommandOptions(nil)
	if err != nil {
		t.Fatal(err)
	}
	if got.address != "0.0.0.0:9090" || got.token != "config-admin" || got.clientToken != "config-client" {
		t.Fatalf("config options = %#v", got)
	}
	configDir := filepath.Dir(path)
	if got.dataDir != filepath.Join(configDir, "config-data") ||
		got.database != filepath.Join(configDir, "config-data", "custom.db") ||
		got.webDir != filepath.Join(configDir, "config-web") {
		t.Fatalf("config paths = %#v", got)
	}

	// Environment variables override the file, explicit flags override both.
	t.Setenv("MAHOUJIN_ADDR", "127.0.0.1:9300")
	t.Setenv("MAHOUJIN_ADMIN_TOKEN", "env-admin")
	t.Setenv("MAHOUJIN_CLIENT_TOKEN", "env-client")
	t.Setenv("MAHOUJIN_DATA_DIR", "./env-data")
	got, err = parseCommandOptions(nil)
	if err != nil {
		t.Fatal(err)
	}
	if got.address != "127.0.0.1:9300" || got.token != "env-admin" || got.clientToken != "env-client" || got.dataDir != "./env-data" {
		t.Fatalf("environment options = %#v", got)
	}
	got, err = parseCommandOptions([]string{"--host", "0.0.0.0", "--port", "9400", "--admin-token", "flag-admin", "--client-token", "flag-client"})
	if err != nil {
		t.Fatal(err)
	}
	if got.address != "0.0.0.0:9400" || got.token != "flag-admin" || got.clientToken != "flag-client" {
		t.Fatalf("flag options = %#v", got)
	}
}

func TestServerDeploymentTOMLParses(t *testing.T) {
	dir := filepath.Join("..", "..", "deploy")
	t.Setenv("MAHOUJIN_CONFIG", filepath.Join(dir, "mahoujin.toml"))
	t.Setenv("MAHOUJIN_ADDR", "")
	t.Setenv("MAHOUJIN_ADMIN_TOKEN", "")
	t.Setenv("MAHOUJIN_CLIENT_TOKEN", "")
	t.Setenv("MAHOUJIN_DATA_DIR", "")
	got, err := parseCommandOptions(nil)
	if err != nil {
		t.Fatal(err)
	}
	if got.address != "0.0.0.0:8080" || got.token != "" || got.clientToken != "" ||
		got.dataDir != filepath.Join(dir, "data") || got.runtimeFile != filepath.Join(dir, "runtime.toml") {
		t.Fatal("the embedded deployment config must reference its local catalog and contain no credentials")
	}
}

func TestParseCommandOptionsRejectsMissingConfig(t *testing.T) {
	t.Setenv("MAHOUJIN_CONFIG", "")
	if _, err := parseCommandOptions([]string{"--config", filepath.Join(t.TempDir(), "absent.toml")}); err == nil {
		t.Fatal("parseCommandOptions() expected an error")
	}
}

func TestParseCommandOptionsHistoryRetention(t *testing.T) {
	t.Setenv("MAHOUJIN_CONFIG", "")
	t.Setenv("MAHOUJIN_HISTORY_RETENTION_DAYS", "30")
	got, err := parseCommandOptions(nil)
	if err != nil || got.historyRetentionDays != 30 {
		t.Fatalf("environment retention = %#v, %v", got, err)
	}
	got, err = parseCommandOptions([]string{"--history-retention-days", "7"})
	if err != nil || got.historyRetentionDays != 7 {
		t.Fatalf("flag retention = %#v, %v", got, err)
	}
	t.Setenv("MAHOUJIN_HISTORY_RETENTION_DAYS", "invalid")
	if _, err := parseCommandOptions(nil); err == nil {
		t.Fatal("invalid history retention was accepted")
	}
}

func TestParseCommandOptionsRejectsInvalidConfig(t *testing.T) {
	tests := []struct {
		name        string
		environment string
		arguments   []string
	}{
		{name: "environment missing port", environment: "127.0.0.1"},
		{name: "environment invalid port", environment: "127.0.0.1:http"},
		{name: "environment port out of range", environment: "127.0.0.1:65536"},
		{name: "flag port zero", arguments: []string{"--port", "0"}},
		{name: "flag port out of range", arguments: []string{"--port", "65536"}},
		{name: "positional argument", arguments: []string{"unexpected"}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv("MAHOUJIN_ADDR", test.environment)
			t.Setenv("MAHOUJIN_ADMIN_TOKEN", "")
			if _, err := parseCommandOptions(test.arguments); err == nil {
				t.Fatal("parseCommandOptions() expected an error")
			}
		})
	}
}
