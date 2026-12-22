package client

import (
	"os"
	"testing"
)

func TestBuildVersion(t *testing.T) {
	data, err := os.ReadFile("version.toml")
	if err != nil {
		t.Fatal(err)
	}
	if v, err := ParseVersion(data); err != nil || v != BuildVersion() {
		t.Fatal("embedded version differs from release configuration", v, err)
	}
	for _, raw := range []string{"", `version = "0.0.0"`, `version = "1.02.3"`, `version = "1.2"`, `version = 1`, "version='1.2.3'\nother='1.2.4'"} {
		if _, err := ParseVersion([]byte(raw)); err == nil {
			t.Errorf("accepted %q", raw)
		}
	}
}
