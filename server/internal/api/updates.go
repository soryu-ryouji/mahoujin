package api

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"

	"mahoujin/contracts/release"
)

func (a *API) SetUpdateDir(dir string) { a.updateDir = dir }

// Re-read the small manifest on each heartbeat so publishing a binary never
// requires restarting the Server. Only the current digest is downloadable.
func (a *API) latest(platform string) *release.Manifest {
	if a.updateDir == "" || !release.ValidPlatform(platform) {
		return nil
	}
	dir := filepath.Join(a.updateDir, platform)
	m, err := release.ReadManifest(filepath.Join(dir, "latest.json"))
	if err != nil || m.Platform != platform {
		return nil
	}
	info, err := os.Lstat(filepath.Join(dir, m.SHA256+".bin"))
	if err != nil || !info.Mode().IsRegular() || info.Size() != m.Size {
		return nil
	}
	return &m
}

func (a *API) handleDownloadUpdate(w http.ResponseWriter, r *http.Request) {
	m := a.latest(r.PathValue("platform"))
	if m == nil || r.PathValue("digest") != m.SHA256 {
		http.NotFound(w, r)
		return
	}
	f, err := os.Open(filepath.Join(a.updateDir, m.Platform, m.SHA256+".bin"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.FormatInt(m.Size, 10))
	_, _ = io.CopyN(w, f, m.Size)
}
