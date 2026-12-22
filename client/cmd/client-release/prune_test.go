package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mahoujin/contracts/release"
)

func TestPruneOnlyOlderPublishedBinaries(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, body []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), body, 0600); err != nil {
			t.Fatal(err)
		}
	}
	binary := func(body string) string {
		id := fmt.Sprintf("%x", sha256.Sum256([]byte(body)))
		write(id+".bin", []byte(body))
		return id
	}
	old, prev, current := binary("old"), binary("previous"), binary("current")
	other := strings.Repeat("a", 64) + ".bin"
	write(other, []byte("not a release"))
	write("custom.bin", []byte("mine"))
	manifest := release.Manifest{Platform: "windows-amd64", Version: "1.2.3", Size: 7, SHA256: current}
	data, _ := json.Marshal(manifest)
	write("latest.json", data)
	before, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	concurrent := binary("another build")
	if err := pruneReleases(dir, before, manifest, prev); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, old+".bin")); !os.IsNotExist(err) {
		t.Fatal("kept obsolete build", err)
	}
	for _, name := range []string{"custom.bin", "latest.json", other, prev + ".bin", current + ".bin", concurrent + ".bin"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
}
