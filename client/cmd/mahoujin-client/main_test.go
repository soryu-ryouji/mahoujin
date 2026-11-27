package main

import (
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
	config, err = parseClientConfig([]string{"--server", "http://127.0.0.1:9060", "--client-id", "client-a", "--host-id", "host-a", "--token", "command-secret"})
	if err != nil || config.Token != "command-secret" {
		t.Fatalf("token override = %#v, %v", config, err)
	}
}

func TestParseClientConfigRequiresToken(t *testing.T) {
	t.Setenv("MAHOUJIN_CLIENT_TOKEN", "")
	if _, err := parseClientConfig([]string{"--server", "http://127.0.0.1:9060", "--client-id", "client-a", "--host-id", "host-a"}); err == nil {
		t.Fatal("expected missing token error")
	}
}
