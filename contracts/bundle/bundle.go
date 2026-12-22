// Package bundle defines Server-managed deployments. No absolute paths,
// executable commands or peer credentials belong in a manifest.
package bundle

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/netip"
	"net/url"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const Prefix = "/worker/v1/blobs/"
const ServerPrefix = "/api/v1/client/blobs/"

// fieldDigest preserves the v1 framing. It is a checksum, not authentication;
// the HTTP endpoints require a client token or a short-lived deployment grant.
func fieldDigest(fields ...string) string {
	h := sha256.New()
	for _, v := range fields {
		h.Write([]byte(v))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

func ServerBlobProof(ticket, deployment, target, digest string) string {
	return fieldDigest("server-blob-v1", ticket, deployment, target, digest)
}

func PeerBlobProof(ticket, source, target, digest string, minute int64) string {
	return fieldDigest("blob-v1", ticket, source, target, digest, strconv.FormatInt(minute, 10))
}

// Only an authorized catalog archive may be extracted.
func RuntimePath(p string) bool {
	base, ok := strings.CutPrefix(p, "runtimes/")
	ext := path.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	return ok && (ext == ".7z" || ext == ".zip") && Name.MatchString(stem) && !strings.HasSuffix(stem, ".") && filepath.IsLocal(p)
}

const ChunkSize int64 = 32 << 20

// Bound each read so a revoked grant cannot keep a whole model streaming.
func ValidRange(header string) bool {
	raw, ok := strings.CutPrefix(header, "bytes=")
	start, end, ranged := strings.Cut(raw, "-")
	lo, err1 := strconv.ParseUint(start, 10, 63)
	hi, err2 := strconv.ParseUint(end, 10, 63)
	return ok && ranged && err1 == nil && err2 == nil && hi >= lo && hi-lo < uint64(ChunkSize)
}

var Name = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$`)
var Digest = regexp.MustCompile(`^[0-9a-f]{64}$`)

// Files are relative to the local ComfyUI installation. Pipeline definitions
// are content-addressed JSON, identified by name rather than a remote path.
type File struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

type Manifest struct {
	Revision      string   `json:"id"`
	Name          string   `json:"name"`
	Version       string   `json:"version"`
	Pipelines     []File   `json:"pipelines"`
	Files         []File   `json:"files"`
	Checksum      string   `json:"signature"` // v1 name and position are part of the persisted ID format.
	RequiredNodes []string `json:"requiredNodes,omitempty"`
	// The Server resolves catalog names to immutable direct dependency IDs.
	DependsOn []string `json:"dependsOn,omitempty"`
}

func (m Manifest) ID() string {
	m.Checksum, m.Revision = "", ""
	b, _ := json.Marshal(m)
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

func (m Manifest) WithRevision() Manifest {
	m.Revision = m.ID()
	m.Checksum = manifestChecksum(m.Revision)
	return m
}

func manifestChecksum(revision string) string {
	return fieldDigest("manifest-v1", "@server", revision)
}

func ValidPath(p string) bool {
	if len(p) > 240 || !filepath.IsLocal(p) || path.Clean(p) != p || strings.ContainsAny(p, "\\:*?\"<>|\x00\r\n") {
		return false
	}
	parts := strings.Split(p, "/")
	for _, part := range parts {
		if part == "" || strings.HasPrefix(part, ".") || strings.TrimSpace(part) != part || strings.HasSuffix(part, ".") {
			return false
		}
	}
	if len(parts) < 3 {
		return false
	}
	ext := strings.ToLower(path.Ext(p))
	switch parts[0] {
	case "models":
		if parts[1] == "qwen-tts" {
			return qwenTTSPath(strings.TrimPrefix(p, "models/qwen-tts/"))
		}
		return slices.Contains([]string{"checkpoints", "diffusion_models", "unet", "vae", "clip", "clip_vision", "text_encoders", "loras", "controlnet", "background_removal", "embeddings", "upscale_models"}, parts[1]) && (ext == ".safetensors" || ext == ".gguf")
	case "input":
		return parts[1] == "shared" && slices.Contains([]string{".png", ".jpg", ".jpeg", ".webp", ".wav", ".mp3", ".flac", ".ogg"}, ext)
	}
	return false
}

// Transformers loads these local sidecars alongside the two Qwen3-TTS
// checkpoints. Do not allow arbitrary JSON, text or code under models/.
func qwenTTSPath(rel string) bool {
	dir, file, _ := strings.Cut(rel, "/")
	switch dir {
	case "Qwen3-TTS-12Hz-1.7B-Base", "Qwen3-TTS-12Hz-1.7B-VoiceDesign":
		if !strings.HasPrefix(file, "speech_tokenizer/") {
			return slices.Contains([]string{"config.json", "generation_config.json", "merges.txt", "model.safetensors", "preprocessor_config.json", "tokenizer_config.json", "vocab.json"}, file)
		}
		file = strings.TrimPrefix(file, "speech_tokenizer/")
	case "Qwen3-TTS-Tokenizer-12Hz":
		// Same files as the nested speech_tokenizer directory.
	default:
		return false
	}
	return slices.Contains([]string{"config.json", "configuration.json", "model.safetensors", "preprocessor_config.json"}, file)
}

func (m Manifest) Valid() bool {
	if m.Revision != m.ID() || !Name.MatchString(m.Name) || !Name.MatchString(m.Version) || m.Checksum != manifestChecksum(m.Revision) || len(m.Pipelines)+len(m.Files)+len(m.DependsOn) == 0 || len(m.Pipelines) > 64 || len(m.Files) > 256 || len(m.DependsOn) > 31 {
		return false
	}
	for i, id := range m.DependsOn {
		if !Digest.MatchString(id) || id == m.Revision || slices.Contains(m.DependsOn[:i], id) {
			return false
		}
	}
	seen := map[string]bool{}
	for _, f := range m.Pipelines {
		if !Name.MatchString(f.Path) || seen[f.Path] || !Digest.MatchString(f.SHA256) || f.Size < 1 || f.Size > 8<<20 {
			return false
		}
		seen[f.Path] = true
	}
	for _, f := range m.Files {
		k := strings.ToLower(f.Path)
		if (!ValidPath(f.Path) && !RuntimePath(f.Path) && PluginName(f.Path) == "") || seen[k] || !Digest.MatchString(f.SHA256) || f.Size < 1 || f.Size > 256<<30 {
			return false
		}
		seen[k] = true
	}
	plugins := m.Plugins()
	if !plugins.Valid() || len(m.RequiredNodes) > 64 || (len(plugins) > 0 && len(m.RequiredNodes) == 0) {
		return false
	}
	for i, n := range m.RequiredNodes {
		if len(n) > 128 || strings.TrimSpace(n) == "" || strings.ContainsAny(n, "\r\n\x00") || slices.Contains(m.RequiredNodes[:i], n) {
			return false
		}
	}
	return true
}

// Do not turn the receiving Client into an arbitrary HTTP fetcher. No DNS,
// credentials, redirects, proxy targets or URL paths in peer addresses.
func LAN(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || raw != u.Scheme+"://"+u.Host || u.Port() == "" {
		return false
	}
	if port, err := strconv.ParseUint(u.Port(), 10, 16); err != nil || port == 0 {
		return false
	}
	ip, err := netip.ParseAddr(u.Hostname())
	if err != nil || ip.Zone() != "" {
		return false
	}
	ip = ip.Unmap()
	return ip.IsPrivate() || ip.IsLoopback() || netip.MustParsePrefix("100.64.0.0/10").Contains(ip)
}

type Status struct {
	ID      string `json:"id"`
	State   string `json:"state"`
	Done    int64  `json:"done"`
	Reused  int64  `json:"reused"`
	Message string `json:"message,omitempty"`
}

type Inventory struct {
	ProfileID  string   `json:"profileId,omitempty"`
	Binding    string   `json:"binding,omitempty"`
	Ready      bool     `json:"ready,omitempty"`
	Resource   string   `json:"resource"`
	AcceptFrom []string `json:"acceptFrom,omitempty"`

	TrustedCode    bool     `json:"trustedCode,omitempty"` // v1 compatibility, not an authorization decision.
	ExternalPython bool     `json:"externalPython,omitempty"`
	ShareCache     bool     `json:"shareCache,omitempty"`
	Installed      []string `json:"installed,omitempty"`
	Status         *Status  `json:"status,omitempty"`
}

func (v Inventory) Valid() bool {
	if !Name.MatchString(v.Resource) || !Digest.MatchString(v.Binding) || !Digest.MatchString(v.ProfileID) || len(v.AcceptFrom) > 64 || len(v.Installed) > 32 {
		return false
	}
	for i, id := range v.AcceptFrom {
		if !Name.MatchString(id) || slices.Contains(v.AcceptFrom[:i], id) {
			return false
		}
	}
	for i, id := range v.Installed {
		if !Digest.MatchString(id) || slices.Contains(v.Installed[:i], id) {
			return false
		}
	}
	s := v.Status
	return s == nil || (Name.MatchString(s.ID) && s.Done >= 0 && s.Reused >= 0 && s.Reused <= s.Done && len(s.Message) <= 512 && slices.Contains([]string{"checking", "downloading", "verifying", "draining", "complete", "failed"}, s.State))
}

type Request struct {
	Replace bool `json:"replace,omitempty"`

	Target  string   `json:"target"`
	Bundles []string `json:"bundles"` // immutable manifest IDs
}

type Deployment struct {
	// The previous confirmed lock survives failed, cancelled and pending changes.
	Assigned map[string]string `json:"assigned,omitempty"`
	Repair   bool              `json:"repair,omitempty"`
	// Server-only template locks survive missing cache files and restarts.
	// These are not executable revisions and never appear in a Pull.
	CacheRefs    []string `json:"cacheRefs,omitempty"`
	AssignedRefs []string `json:"assignedRefs,omitempty"`
	ProfileID    string   `json:"profileId,omitempty"`
	Request
	Status
	Resource  string   `json:"resource"`
	Names     []string `json:"names"`
	Pipelines []string `json:"pipelines"`
	Total     int64    `json:"total"`
}

func (d Deployment) AssignedIDs() []string {
	var ids []string
	for _, id := range d.Assigned {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

func (d Deployment) Active() bool {
	return d.State != "" && d.State != "complete" && d.State != "failed" && d.State != "cancelled"
}

type Grant struct {
	Token   string   `json:"token"`
	Target  string   `json:"target"`
	Bundles []string `json:"bundles"`
}

type Pull struct {
	Clear bool   `json:"clear,omitempty"`
	ID    string `json:"id"`

	Resource  string     `json:"resource"`
	Endpoint  string     `json:"endpoint"`
	Mirror    string     `json:"mirror,omitempty"`
	Token     string     `json:"token"`
	Manifests []Manifest `json:"manifests"`
}

type Control struct {
	Reconfigure bool    `json:"reconfigure,omitempty"`
	Proof       string  `json:"proof,omitempty"`
	Grants      []Grant `json:"grants,omitempty"`
	Pull        *Pull   `json:"pull,omitempty"`
	Activate    string  `json:"activate,omitempty"`
}
