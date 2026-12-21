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
	if err := os.WriteFile(filepath.Join(filepath.Dir(path), "image.json"), []byte(`{"name":"test","provider":"comfyui","kind":"image","description":"test","config":{}}`), 0600); err != nil {
		t.Fatal(err)
	}
	content := `server_url = "http://127.0.0.1:9060"
client_id = "client-a"
host_id = "host-a"
token = "file-secret"
listen = "0.0.0.0:9100"
advertise_url = "http://192.168.1.11:9100/"
interval = "3s"

[[resources]]
id = "comfyui"
name = "ComfyUI"
provider = "comfyui"
base_url = "http://127.0.0.1:8188/"
pipeline_files = ["image.json"]

[[resources]]
id = "comfyui-auto"
provider = "comfyui"
base_url = "http://127.0.0.1:8189"

[[resources]]
id = "comfyui-both"
provider = "comfyui"
base_url = "http://127.0.0.1:8190"
pipeline_files = ["image.json"]
auto_pipelines = true

[[resources]]
id = "disabled"
provider = "comfyui"
base_url = "http://127.0.0.1:8191"
pipeline_files = []
enabled = false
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
		t.Fatalf("agent address = %#v", config)
	}
	if len(config.Resources) != 4 {
		t.Fatalf("resources = %#v", config.Resources)
	}
	if config.Resources[0].ID != "comfyui" || config.Resources[0].BaseURL != "http://127.0.0.1:8188" ||
		!config.Resources[0].Enabled || config.Resources[0].AutoPipelines {
		t.Fatalf("manual resource defaults = %#v", config.Resources[0])
	}
	if config.Resources[1].ID != "comfyui-auto" || !config.Resources[1].AutoPipelines ||
		len(config.Resources[1].Definitions) != 0 {
		t.Fatalf("omitted pipelines must opt into auto discovery: %#v", config.Resources[1])
	}
	if !config.Resources[2].AutoPipelines || len(config.Resources[2].Definitions) != 1 {
		t.Fatalf("explicit autoPipelines must win over the manual default: %#v", config.Resources[2])
	}
	if config.Resources[3].Name != "disabled" || config.Resources[3].Enabled || config.Resources[3].AutoPipelines {
		t.Fatalf("explicit empty pipelines must disable auto discovery: %#v", config.Resources[3])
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
	invalidResource := filepath.Join(t.TempDir(), "invalid.toml")
	if err := os.WriteFile(invalidResource, []byte(`server_url = "http://127.0.0.1:9060"

[[resources]]
id = "comfyui"
provider = "comfyui"
base_url = "file:///tmp/socket"
`), 0o600); err != nil {
		t.Fatal(err)
	}
	duplicateResource := filepath.Join(t.TempDir(), "duplicate.toml")
	if err := os.WriteFile(duplicateResource, []byte(`server_url = "http://127.0.0.1:9060"

[[resources]]
id = "a"
provider = "comfyui"
base_url = "http://127.0.0.1:8188"

[[resources]]
id = "a"
provider = "comfyui"
base_url = "http://127.0.0.1:8189"
`), 0o600); err != nil {
		t.Fatal(err)
	}
	unknownField := filepath.Join(t.TempDir(), "unknown.toml")
	if err := os.WriteFile(unknownField, []byte(`server_url = "http://127.0.0.1:9060"
unknown = 1
`), 0o600); err != nil {
		t.Fatal(err)
	}
	unknownResourceField := filepath.Join(t.TempDir(), "unknown-resource.toml")
	if err := os.WriteFile(unknownResourceField, []byte(`server_url = "http://127.0.0.1:9060"

[[resources]]
id = "comfyui"
provider = "comfyui"
base_url = "http://127.0.0.1:8188"
typo = true
`), 0o600); err != nil {
		t.Fatal(err)
	}
	advertiseWithPath := filepath.Join(t.TempDir(), "advertise.toml")
	if err := os.WriteFile(advertiseWithPath, []byte(`server_url = "http://127.0.0.1:9060"
token = "secret"
advertise_url = "http://127.0.0.1:9100/mahoujin"

[[resources]]
id = "comfyui"
provider = "comfyui"
base_url = "http://127.0.0.1:8188"
`), 0o600); err != nil {
		t.Fatal(err)
	}
	legacyJSON := filepath.Join(t.TempDir(), "legacy.json")
	if err := os.WriteFile(legacyJSON, []byte(`{"serverUrl":"http://127.0.0.1:9060"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name      string
		arguments []string
	}{
		{name: "missing explicit config", arguments: []string{"--config", filepath.Join(t.TempDir(), "absent.toml")}},
		{name: "invalid resource url", arguments: []string{"--config", invalidResource}},
		{name: "duplicate resource", arguments: []string{"--config", duplicateResource}},
		{name: "unknown config field", arguments: []string{"--config", unknownField}},
		{name: "unknown resource field", arguments: []string{"--config", unknownResourceField}},
		{name: "advertise url with path", arguments: []string{"--config", advertiseWithPath}},
		{name: "legacy json config", arguments: []string{"--config", legacyJSON}},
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
			if test.name == "legacy json config" && !strings.Contains(err.Error(), "TOML") {
				t.Fatalf("legacy JSON error should mention TOML: %v", err)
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
	resources, err := file.NormalizeResources()
	if err != nil {
		t.Fatal(err)
	}
	if len(resources) != 1 || resources[0].ID != "comfyui-main" || !resources[0].AutoPipelines ||
		len(resources[0].Definitions) != 0 {
		t.Fatalf("example resources = %#v", resources)
	}
}
