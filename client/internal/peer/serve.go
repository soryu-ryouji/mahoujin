package peer

import (
	"bytes"
	"context"
	"crypto/hmac"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"mahoujin/contracts/bundle"
	"mahoujin/contracts/model"
)

type blob struct {
	data     []byte
	file     bundle.File
	modified int64
	owners   []string
}

// Only locally selected publications are offered as independent peer bundles.
// Server cache replicas have a separate, explicit share_cache opt-in.
func (m *Manager) Index(ctx context.Context, resources []model.ClientResource) {
	if m == nil || len(m.cfg.Bundles) == 0 {
		return
	}
	m.mu.Lock()
	m.inventory.Index = "索引中"
	m.mu.Unlock()
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		blobs := map[string]blob{}
		var offers []bundle.Manifest
		pubs := resources[m.index].Publications
		for _, b := range m.cfg.Bundles {
			pack := bundle.Manifest{Name: b.Name, Version: b.Version}
			for _, name := range b.Pipelines {
				i := slices.IndexFunc(pubs, func(p model.Publication) bool { return p.Name == name })
				if i < 0 {
					break
				}
				data, err := json.Marshal(pubs[i].Definition)
				if err != nil {
					break
				}
				f := bundle.File{Path: name, SHA256: pubs[i].Digest, Size: int64(len(data))}
				pack.Pipelines = append(pack.Pipelines, f)
				if _, ok := blobs[f.SHA256]; !ok {
					blobs[f.SHA256] = blob{data: data}
				}
			}
			for _, path := range b.Files {
				f, err := m.fileInfo(ctx, path)
				if err != nil {
					m.log.Warn("资源包索引失败", "name", b.Name, "error", err)
					break
				}
				pack.Files = append(pack.Files, f)
				m.cacheMu.Lock()
				modified := m.cache[path].Modified
				m.cacheMu.Unlock()
				if _, ok := blobs[f.SHA256]; !ok {
					blobs[f.SHA256] = blob{file: f, modified: modified}
				}
			}
			pack.Revision = pack.ID()
			pack.Signature = m.mac("manifest-v1", m.id, pack.Revision)
			if len(pack.Files) != len(b.Files) || len(pack.Pipelines) != len(b.Pipelines) || !pack.Valid() {
				continue
			}
			for _, f := range slices.Concat(pack.Pipelines, pack.Files) {
				obj := blobs[f.SHA256]
				obj.owners = append(obj.owners, pack.Revision)
				blobs[f.SHA256] = obj
			}
			offers = append(offers, pack)
		}
		m.saveIndex()
		m.mu.Lock()
		defer m.mu.Unlock()
		m.inventory.Index = ""
		if len(offers) != len(m.cfg.Bundles) {
			m.inventory.Index = fmt.Sprintf("已索引 %d/%d 个包，请检查源文件", len(offers), len(m.cfg.Bundles))
		}
		m.blobs = blobs
		m.inventory.Offers = offers
	}()
}

// A short-lived proof is valid only for the selected deployment, source,
// destination and content digest. Neither shared key is sent to the peer.
func (m *Manager) proof(ticket, source, target, digest string, minute int64) string {
	return "Bearer " + m.mac("blob-v1", ticket, source, target, digest, strconv.FormatInt(minute, 10))
}

func (m *Manager) authorized(auth, digest string, now time.Time) (blob, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	obj := m.blobs[digest]
	if !now.Before(m.expires) {
		return blob{}, false
	}
	for _, g := range m.grants {
		for _, slot := range []int64{now.Unix() / 60, now.Unix()/60 - 1, now.Unix()/60 + 1} {
			if !hmac.Equal([]byte(auth), []byte(m.proof(g.Token, m.id, g.Target, digest, slot))) {
				continue
			}
			if slices.ContainsFunc(obj.owners, func(id string) bool { return slices.Contains(g.Bundles, id) }) {
				return obj, true
			}
			if m.cfg.ShareCache {
				for _, pack := range m.active {
					if pack.Source != bundle.Server || !slices.Contains(g.Bundles, pack.Manifest.Revision) {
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
	if obj.data != nil {
		http.ServeContent(w, r, digest, time.Time{}, bytes.NewReader(obj.data))
		return
	}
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
