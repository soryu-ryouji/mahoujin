package update

import (
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

var attemptName = regexp.MustCompile(`^attempt-[0-9]{1,10}$`)

// Only reap abandoned downloads or committed trials. An unconfirmed backup
// might be the only working Client after an interrupted replacement.
func cleanupAttempts(root string, now time.Time, log *slog.Logger) {
	dir := filepath.Join(root, "updates")
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		log.Warn("读取更新目录失败", "error", err)
		return
	}
	cutoff := now.Add(-7 * 24 * time.Hour)
	for _, e := range entries {
		if !e.IsDir() || !attemptName.MatchString(e.Name()) {
			continue
		}
		path := filepath.Join(dir, e.Name())
		info, err := e.Info()
		if err != nil || !info.ModTime().Before(cutoff) || !abandoned(path, cutoff) {
			continue
		}
		if err := os.RemoveAll(path); err != nil {
			log.Warn("清理过期更新失败", "error", err)
		}
	}
}

func abandoned(dir string, cutoff time.Time) bool {
	files, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	var backup, accepted bool
	for _, file := range files {
		info, err := file.Info()
		if err != nil || !info.Mode().IsRegular() || !info.ModTime().Before(cutoff) {
			return false
		}
		switch file.Name() {
		case "candidate", "verified", "ready":
		case "prepared", "previous":
			backup = true
		case "accepted":
			accepted = true
		default:
			return false
		}
	}
	return !backup || accepted
}
