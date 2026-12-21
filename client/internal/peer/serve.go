package peer

import (
	"crypto/hmac"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"mahoujin/contracts/bundle"
)

type blob struct {
	file     bundle.File
	modified int64
}

// A short-lived proof is valid only for the selected deployment, source,
// destination and content digest. Neither shared key is sent to the peer.
func (m *Manager) proof(ticket, source, target, digest string, minute int64) string {
	return "Bearer " + m.mac("blob-v1", ticket, source, target, digest, strconv.FormatInt(minute, 10))
}

func (m *Manager) authorized(auth, digest string, now time.Time) (blob, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.cfg.ShareCache || !now.Before(m.expires) {
		return blob{}, false
	}
	for _, g := range m.grants {
		for _, slot := range []int64{now.Unix() / 60, now.Unix()/60 - 1, now.Unix()/60 + 1} {
			if !hmac.Equal([]byte(auth), []byte(m.proof(g.Token, m.id, g.Target, digest, slot))) {
				continue
			}
			for _, pack := range m.active {
				if !slices.Contains(g.Bundles, pack.Manifest.Revision) {
					continue
				}
				for _, f := range pack.Manifest.Files {
					if f.SHA256 != digest {
						continue
					}
					m.cacheMu.Lock()
					entry := m.cache[f.Path]
					m.cacheMu.Unlock()
					if entry.File == f {
						return blob{file: f, modified: entry.Modified}, true
					}
				}
			}
		}
	}
	return blob{}, false
}

func (m *Manager) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	digest, ok := strings.CutPrefix(r.URL.Path, bundle.Prefix)
	if !ok || !bundle.Digest.MatchString(digest) || r.Method != "GET" || r.URL.RawQuery != "" || strings.Contains(r.Header.Get("Range"), ",") {
		http.NotFound(w, r)
		return
	}
	obj, ok := m.authorized(r.Header.Get("Authorization"), digest, time.Now())
	if !ok {
		http.Error(w, "unauthorized", 401)
		return
	}
	// Require the same bounded, single-range format used by the puller.
	// Recheck the grant on every chunk instead of allowing an unbounded GET.
	if !bundle.ValidRange(r.Header.Get("Range")) {
		http.Error(w, "invalid range", http.StatusRequestedRangeNotSatisfiable)
		return
	}
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(2 * time.Minute))
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Cache-Control", "no-store")
	f, err := m.open(filepath.FromSlash(obj.file.Path))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || fi.Size() != obj.file.Size || fi.ModTime().UnixNano() != obj.modified {
		http.Error(w, "content changed", 409)
		return
	}
	http.ServeContent(w, r, digest, time.Time{}, f)
}
