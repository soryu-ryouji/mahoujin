package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mahoujin/contracts/release"
)

func TestPublishVersionCannotBeOverriddenOrReused(t *testing.T) {
	t.Chdir(t.TempDir())
	const platform = "windows-amd64"
	const out = "updates"
	if err := os.WriteFile("version.toml", []byte(`version = "2.1.3"`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := publish("9.9.9", platform, out); err == nil || !strings.Contains(err.Error(), "不一致") {
		t.Fatal(err)
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatal("wrote output for invalid release")
	}
	dir := filepath.Join(out, platform)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	m := release.Manifest{Version: "2.1.3", Platform: platform, Size: 1, SHA256: strings.Repeat("a", 64)}
	raw, _ := json.Marshal(m)
	if err := os.WriteFile(filepath.Join(dir, "latest.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	if err := publish("", platform, out); err == nil || !strings.Contains(err.Error(), "必须高于 2.1.3") {
		t.Fatal(err)
	}
}
