package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mahoujin/client/internal/config"
	"mahoujin/client/internal/heartbeat"
)

func TestParseClientConfig(t *testing.T) {
	t.Setenv("MAHOUJIN_SYNC_KEY", "")
	t.Setenv("MAHOUJIN_CLIENT_TOKEN", "environment-secret")
	config, err := parseClientConfig([]string{"--server", "http://127.0.0.1:9060", "--client-id", "client-a", "--host-id", "host-a", "--once"})
	if err != nil {
		t.Fatal(err)
	}
	if config.Token != "environment-secret" || config.HostID != "host-a" || config.Interval != 5*time.Second || !config.Once {
		t.Fatalf("config = %#v", config)
	}
	if len(config.Resources) != 0 || config.AdvertiseURL != "" {
		t.Fatalf("monitor-only client unexpectedly exposes resources: %#v", config)
	}
	config, err = parseClientConfig([]string{"--server", "http://127.0.0.1:9060", "--client-id", "client-a", "--host-id", "host-a", "--token", "command-secret"})
	if err != nil || config.Token != "command-secret" {
		t.Fatalf("token override = %#v, %v", config, err)
	}
}

func TestParseClientConfigFile(t *testing.T) {
	t.Setenv("MAHOUJIN_CLIENT_TOKEN", "")
	path := filepath.Join(t.TempDir(), "client.toml")
	t.Setenv("MAHOUJIN_SYNC_KEY", strings.Repeat("s", 32))
	content := `server_url = "http://127.0.0.1:9060"
client_id = "client-a"
host_id = "host-a"
token = "file-secret"
listen = "0.0.0.0:9100"
advertise_url = "http://192.168.1.11:9100/"
interval = "3s"

[client]
root = 'data'
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	config, err := parseClientConfig([]string{"--config", path})
	if err != nil {
		t.Fatal(err)
	}
	if config.ServerURL != "http://127.0.0.1:9060" || config.Token != "file-secret" || config.Interval != 3*time.Second {
		t.Fatalf("config = %#v", config)
	}
	if config.AdvertiseURL != "http://192.168.1.11:9100" || config.Listen != "0.0.0.0:9100" {
		t.Fatalf("client address = %#v", config)
	}
	if len(config.Resources) != 0 || config.Policy == nil || config.Policy.Root != filepath.Join(filepath.Dir(path), "data") ||
		config.Policy.ComfyUIDir != filepath.Join(filepath.Dir(path), "data", "assets", "comfyui") {
		t.Fatal("client must wait for the Server profile")
	}

	t.Setenv("MAHOUJIN_CLIENT_TOKEN", "environment-secret")
	config, err = parseClientConfig([]string{"--config", path})
	if err != nil || config.Token != "environment-secret" {
		t.Fatalf("environment did not override config: %#v, %v", config, err)
	}
	config, err = parseClientConfig([]string{"--config", path, "--token", "flag-secret"})
	if err != nil || config.Token != "flag-secret" {
		t.Fatalf("flag did not override environment: %#v, %v", config, err)
	}
}

func TestParseClientConfigRejectsInvalidInput(t *testing.T) {
	t.Setenv("MAHOUJIN_CLIENT_TOKEN", "secret")
	unknownField := filepath.Join(t.TempDir(), "unknown.toml")
	if err := os.WriteFile(unknownField, []byte(`server_url = "http://127.0.0.1:9060"
unknown = 1
`), 0o600); err != nil {
		t.Fatal(err)
	}
	advertiseWithPath := filepath.Join(t.TempDir(), "advertise.toml")
	if err := os.WriteFile(advertiseWithPath, []byte(`server_url = "http://127.0.0.1:9060"
token = "secret"
advertise_url = "http://127.0.0.1:9100/mahoujin"
`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MAHOUJIN_SYNC_KEY", strings.Repeat("s", 32))
	tests := []struct {
		name      string
		arguments []string
	}{
		{name: "missing explicit config", arguments: []string{"--config", filepath.Join(t.TempDir(), "absent.toml")}},
		{name: "unknown config field", arguments: []string{"--config", unknownField}},
		{name: "advertise url with path", arguments: []string{"--config", advertiseWithPath}},
		{name: "missing server", arguments: []string{"--token", "secret"}},
		{name: "invalid listen", arguments: []string{"--server", "http://127.0.0.1:9060", "--listen", "not-a-port"}},
		{name: "interval too short", arguments: []string{"--server", "http://127.0.0.1:9060", "--interval", "500ms"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := parseClientConfig(test.arguments)
			if err == nil {
				t.Fatal("parseClientConfig() expected an error")
			}
		})
	}
}

func TestFormatGPUStatus(t *testing.T) {
	utilization := 42.0
	temperature := 60.0
	got := formatGPUStatus([]heartbeat.GPUMetrics{{
		Index: 0, Utilization: &utilization, MemoryUsed: 2 * 1024 * 1024 * 1024,
		MemoryTotal: 8 * 1024 * 1024 * 1024, Temperature: &temperature,
	}})
	if got != "GPU 0 42% 2.0 GB/8.0 GB 60°C" {
		t.Fatalf("formatGPUStatus() = %q", got)
	}
	if got := formatGPUStatus(nil); got != "未采集到 GPU" {
		t.Fatalf("empty formatGPUStatus() = %q", got)
	}
	if got := formatBytes(1536); got != "1.5 KB" {
		t.Fatalf("formatBytes(1536) = %q", got)
	}
}

func TestFormatSystemStatus(t *testing.T) {
	cpu := 37.5
	got := formatSystemStatus(&heartbeat.SystemMetrics{
		CPUUtilization: &cpu, MemoryUsed: 2 * 1024 * 1024 * 1024, MemoryTotal: 16 * 1024 * 1024 * 1024,
	})
	if got != "CPU 38% · 内存 2.0 GB/16.0 GB" {
		t.Fatalf("formatSystemStatus() = %q", got)
	}
	if got := formatSystemStatus(&heartbeat.SystemMetrics{MemoryTotal: 16 * 1024 * 1024 * 1024}); got != "CPU — · 内存 0 B/16.0 GB" {
		t.Fatalf("formatSystemStatus() without CPU = %q", got)
	}
	if got := formatSystemStatus(nil); got != "未采集到 CPU/内存" {
		t.Fatalf("empty formatSystemStatus() = %q", got)
	}
}

func TestExampleTOMLParses(t *testing.T) {
	file, err := config.Load(filepath.Join("..", "..", "mahoujin-client.example.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if file.Client != nil {
		t.Fatal("template should not require a local workload policy")
	}
}
