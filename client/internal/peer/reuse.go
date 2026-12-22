package peer

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"mahoujin/contracts/bundle"
)

type localSource struct {
	path string
	info os.FileInfo
}

// The index is a hint, not proof of content. Re-hash an existing model once
// before sharing its storage with any new paths, even on an mtime cache hit.
func (m *Manager) reusableModels(ctx context.Context, missing []bundle.File) (map[string]localSource, error) {
	want := make(map[string]int64)
	for _, f := range missing {
		if strings.HasPrefix(f.Path, "models/") {
			want[f.SHA256] = f.Size
		}
	}
	found := make(map[string]localSource)
	if len(want) == 0 {
		return found, nil
	}
	var candidates []bundle.File
	m.cacheMu.Lock()
	for path, entry := range m.cache {
		f := entry.File
		if want[f.SHA256] == f.Size && f.Size > 0 && path == f.Path && strings.HasPrefix(path, "models/") && bundle.ValidPath(path) {
			candidates = append(candidates, f)
		}
	}
	m.cacheMu.Unlock()
	for _, f := range candidates {
		if _, ok := found[f.SHA256]; ok {
			continue
		}
		path := filepath.FromSlash(f.Path)
		file, err := m.open(path)
		if err != nil {
			continue
		}
		before, err := file.Stat()
		if err != nil || before.Size() != f.Size {
			file.Close()
			continue
		}
		digest, err := hash(ctx, file)
		file.Close()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil || !sameSource(m.root, path, before) {
			continue
		}
		if digest != f.SHA256 {
			// Do not keep trusting an mtime hit that a full hash disproved.
			m.cacheMu.Lock()
			if m.cache[f.Path].File == f {
				delete(m.cache, f.Path)
				m.cacheDirty = true
			}
			m.cacheMu.Unlock()
			continue
		}
		found[digest] = localSource{path, before}
	}
	return found, nil
}

// Prefer root-relative operations where available; retain Go 1.24 support.
func (m *Manager) link(from, to string) error {
	if root, ok := any(m.root).(interface{ Link(string, string) error }); ok {
		return root.Link(from, to)
	}
	return os.Link(filepath.Join(m.cfg.Root, from), filepath.Join(m.cfg.Root, to))
}

func sameSource(root *os.Root, path string, expected os.FileInfo) bool {
	fi, err := root.Lstat(path)
	return err == nil && fi.Mode().IsRegular() && os.SameFile(fi, expected) && fi.Size() == expected.Size() && fi.ModTime().Equal(expected.ModTime())
}
