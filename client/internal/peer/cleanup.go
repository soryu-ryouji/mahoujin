package peer

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"mahoujin/contracts/bundle"
)

var scratchName = regexp.MustCompile(`^(runtime-|plugins-|\.pending-)[0-9]{1,10}$`)

// Only inspect this Client/resource's private staging area, never model,
// plugin or user directories. Called before starting transfers, not on ticks.
func (m *Manager) cleanupScratch(now time.Time, keep map[string]bool) {
	if err := m.checkPath(m.dir, false); err != nil {
		return
	}
	dir, err := m.root.Open(m.dir)
	if err != nil {
		return
	}
	entries, err := dir.ReadDir(-1)
	dir.Close()
	if err != nil {
		m.log.Warn("读取资源暂存目录失败", "error", err)
		return
	}
	for _, e := range entries {
		name := e.Name()
		age := 7 * 24 * time.Hour
		isDir := false
		if digest, part := strings.CutSuffix(name, ".part"); part {
			// Wait for a real plan before expiring abandoned resumable data.
			if keep == nil || keep[digest] || !bundle.Digest.MatchString(digest) {
				continue
			}
			age = 30 * 24 * time.Hour
		} else if scratchName.MatchString(name) {
			isDir = !strings.HasPrefix(name, ".pending-")
		} else {
			continue
		}
		path := filepath.Join(m.dir, name)
		info, err := m.root.Lstat(path)
		if err != nil || info.IsDir() != isDir || (!isDir && !info.Mode().IsRegular()) || !info.ModTime().Before(now.Add(-age)) {
			continue
		}
		if !isDir {
			err = m.root.Remove(path)
		} else if root, ok := any(m.root).(interface{ RemoveAll(string) error }); ok {
			err = root.RemoveAll(path)
		} else if err = m.checkPath(path, false); err == nil {
			err = os.RemoveAll(filepath.Join(m.cfg.Root, path))
		}
		if err != nil {
			m.log.Warn("清理过期资源暂存失败", "error", err)
		}
	}
}
