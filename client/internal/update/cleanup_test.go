package update

import (
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCleanupPreservesRollbackAndUnknownFiles(t *testing.T) {
	root := t.TempDir()
	now := time.Now()
	old := now.Add(-8 * 24 * time.Hour)
	cases := []struct {
		name   string
		files  []string
		remove bool
	}{
		{"attempt-1", []string{"candidate"}, true},
		{"attempt-2", []string{"verified", "previous", "prepared"}, false},
		{"attempt-3", []string{"previous", "accepted", "ready"}, true},
		{"attempt-4", []string{"manual"}, false},
		{"attempt-backup", []string{"candidate"}, false},
		{"attempt-5", []string{"candidate"}, false},
	}
	for _, tc := range cases {
		dir := filepath.Join(root, "updates", tc.name)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		for _, name := range tc.files {
			path := filepath.Join(dir, name)
			if err := os.WriteFile(path, nil, 0600); err != nil {
				t.Fatal(err)
			}
			if tc.name != "attempt-5" {
				if err := os.Chtimes(path, old, old); err != nil {
					t.Fatal(err)
				}
			}
		}
		if err := os.Chtimes(dir, old, old); err != nil {
			t.Fatal(err)
		}
	}
	cleanupAttempts(root, now, slog.Default())
	for _, tc := range cases {
		_, err := os.Stat(filepath.Join(root, "updates", tc.name))
		if os.IsNotExist(err) != tc.remove {
			t.Errorf("%s: %v", tc.name, err)
		}
	}
}
