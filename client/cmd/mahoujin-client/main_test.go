package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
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
	path := filepath.Join(t.TempDir(), "client.json")
	content := `{
	  "serverUrl": "http://127.0.0.1:9060",
	  "clientId": "client-a",
	  "hostId": "host-a",
	  "token": "file-secret",
	  "listen": "0.0.0.0:9100",
	  "advertiseUrl": "http://192.168.1.11:9100/",
	  "interval": "3s",
	  "resources": [
	    {"id": "comfyui", "name": "ComfyUI", "provider": "comfyui", "baseUrl": "http://127.0.0.1:8188/", "pipelines": ["image"]},
	    {"id": "yue2", "provider": "yue2", "baseUrl": "http://127.0.0.1:8000", "pipelines": [], "enabled": false}
	  ]
	}`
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
	if len(config.Resources) != 2 {
		t.Fatalf("resources = %#v", config.Resources)
	}
	if config.Resources[0].ID != "comfyui" || config.Resources[0].BaseURL != "http://127.0.0.1:8188" || !config.Resources[0].Enabled {
		t.Fatalf("resource defaults = %#v", config.Resources[0])
	}
	if config.Resources[1].Name != "yue2" || config.Resources[1].Enabled {
		t.Fatalf("second resource = %#v", config.Resources[1])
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
	invalidResource := filepath.Join(t.TempDir(), "invalid.json")
	if err := os.WriteFile(invalidResource, []byte(`{"serverUrl":"http://127.0.0.1:9060","resources":[{"id":"comfyui","provider":"comfyui","baseUrl":"file:///tmp/socket"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	duplicateResource := filepath.Join(t.TempDir(), "duplicate.json")
	if err := os.WriteFile(duplicateResource, []byte(`{"serverUrl":"http://127.0.0.1:9060","resources":[{"id":"a","provider":"comfyui","baseUrl":"http://127.0.0.1:8188"},{"id":"a","provider":"comfyui","baseUrl":"http://127.0.0.1:8189"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	unknownField := filepath.Join(t.TempDir(), "unknown.json")
	if err := os.WriteFile(unknownField, []byte(`{"serverUrl":"http://127.0.0.1:9060","unknown":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	advertiseWithPath := filepath.Join(t.TempDir(), "advertise.json")
	if err := os.WriteFile(advertiseWithPath, []byte(`{"serverUrl":"http://127.0.0.1:9060","token":"secret","advertiseUrl":"http://127.0.0.1:9100/mahoujin","resources":[{"id":"comfyui","provider":"comfyui","baseUrl":"http://127.0.0.1:8188"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name      string
		arguments []string
	}{
		{name: "missing explicit config", arguments: []string{"--config", filepath.Join(t.TempDir(), "absent.json")}},
		{name: "invalid resource url", arguments: []string{"--config", invalidResource}},
		{name: "duplicate resource", arguments: []string{"--config", duplicateResource}},
		{name: "unknown config field", arguments: []string{"--config", unknownField}},
		{name: "advertise url with path", arguments: []string{"--config", advertiseWithPath}},
		{name: "missing server", arguments: []string{"--token", "secret"}},
		{name: "invalid listen", arguments: []string{"--server", "http://127.0.0.1:9060", "--listen", "not-a-port"}},
		{name: "interval too short", arguments: []string{"--server", "http://127.0.0.1:9060", "--interval", "500ms"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := parseClientConfig(test.arguments); err == nil {
				t.Fatal("parseClientConfig() expected an error")
			}
		})
	}
}
