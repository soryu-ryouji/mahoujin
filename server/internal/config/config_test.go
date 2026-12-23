package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadServerConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mahoujin.toml")
	content := `host = "0.0.0.0"
port = 9090
admin_token = "admin-secret"
client_token = "client-secret"
data_dir = "./data"
database = "./data/custom.db"
web_dir = "./web"
runtime_file = "runtime.toml"
history_retention_days = 30
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	file, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if file.Host == nil || *file.Host != "0.0.0.0" || file.Port == nil || *file.Port != 9090 {
		t.Fatalf("address = %#v", file)
	}
	if file.Token != "admin-secret" || file.ClientToken != "client-secret" {
		t.Fatalf("tokens = %#v", file)
	}
	if file.DataDir != "./data" || file.Database != "./data/custom.db" || file.WebDir != "./web" || file.RuntimeFile != "runtime.toml" {
		t.Fatalf("paths = %#v", file)
	}
	if file.HistoryRetentionDays != 30 {
		t.Fatalf("history retention = %d", file.HistoryRetentionDays)
	}
}

func TestLoadServerConfigRejectsUnknownAndInvalidFields(t *testing.T) {
	tests := []struct {
		name    string
		content string
	}{
		{name: "unknown field", content: "port = 8080\nunknown = true\n"},
		{name: "old catalog field", content: "catalog_file = 'old.toml'\n"},
		{name: "port too low", content: "port = 0\n"},
		{name: "port too high", content: "port = 70000\n"},
		{name: "negative history retention", content: "history_retention_days = -1\n"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "mahoujin.toml")
			if err := os.WriteFile(path, []byte(test.content), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := Load(path); err == nil {
				t.Fatal("Load() expected an error")
			}
		})
	}
}
