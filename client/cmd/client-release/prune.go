package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"mahoujin/contracts/release"
)

// Retain the previous manifest's binary, not merely the second newest mtime.
// Only remove actual content-addressed releases in this platform directory.
func pruneReleases(dir string, entries []os.DirEntry, current release.Manifest, previous string) error {
	var failures []error
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), ".bin")
		if !ok || len(id) != 64 || id == current.SHA256 || id == previous || !e.Type().IsRegular() {
			continue
		}
		info, err := e.Info()
		if err != nil || !info.Mode().IsRegular() || info.Size() > release.MaxSize || info.Size() <= 0 {
			continue
		}
		path := filepath.Join(dir, e.Name())
		candidate := release.Manifest{Version: current.Version, Platform: current.Platform, SHA256: id, Size: info.Size()}
		if !candidate.Valid() {
			continue
		}
		file, err := os.Open(path)
		if err != nil {
			continue
		}
		err = candidate.CopyVerified(io.Discard, file)
		file.Close()
		if err != nil {
			continue
		}
		// Another publisher may already have advanced latest.json.
		latest, err := release.ReadManifest(filepath.Join(dir, "latest.json"))
		if err != nil || latest != current {
			break
		}
		if now, err := os.Lstat(path); err == nil && os.SameFile(now, info) && now.ModTime().Equal(info.ModTime()) && now.Size() == info.Size() {
			if err := os.Remove(path); err != nil {
				failures = append(failures, err)
			}
		}
	}
	return errors.Join(failures...)
}
