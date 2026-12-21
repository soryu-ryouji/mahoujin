// Package bundle defines the opt-in LAN deployment protocol. No absolute paths,
// executable commands or peer credentials belong in a manifest.
package bundle

import (
	"crypto/sha256"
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
	Revision  string `json:"id"`
	Name      string `json:"name"`
	Version   string `json:"version"`
	Pipelines []File `json:"pipelines"`
	Files     []File `json:"files"`
	Signature string `json:"signature"`
}

func (m Manifest) ID() string {
	m.Signature, m.Revision = "", ""
	b, _ := json.Marshal(m)
	return fmt.Sprintf("%x", sha256.Sum256(b))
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
		return slices.Contains([]string{"checkpoints", "diffusion_models", "unet", "vae", "clip", "clip_vision", "text_encoders", "loras", "controlnet", "background_removal", "embeddings", "upscale_models"}, parts[1]) && (ext == ".safetensors" || ext == ".gguf")
	case "input":
		return parts[1] == "shared" && slices.Contains([]string{".png", ".jpg", ".jpeg", ".webp", ".wav", ".mp3", ".flac", ".ogg"}, ext)
	}
	return false
}

func (m Manifest) Valid() bool {
	if m.Revision != m.ID() || !Name.MatchString(m.Name) || !Name.MatchString(m.Version) || !Digest.MatchString(m.Signature) || len(m.Pipelines) == 0 || len(m.Pipelines) > 64 || len(m.Files) > 256 {
		return false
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
		if !ValidPath(f.Path) || seen[k] || !Digest.MatchString(f.SHA256) || f.Size < 1 || f.Size > 256<<30 {
			return false
		}
		seen[k] = true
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
	Resource   string     `json:"resource"`
	AcceptFrom []string   `json:"acceptFrom,omitempty"`
	Offers     []Manifest `json:"offers,omitempty"`
	Installed  []string   `json:"installed,omitempty"`
	Index      string     `json:"index,omitempty"`
	Status     *Status    `json:"status,omitempty"`
}

func (v Inventory) Valid() bool {
	if !Name.MatchString(v.Resource) || len(v.AcceptFrom) > 64 || len(v.Offers) > 32 || len(v.Installed) > 64 || len(v.Index) > 256 {
		return false
	}
	for _, s := range v.AcceptFrom {
		if !Name.MatchString(s) {
			return false
		}
	}
	for _, s := range v.Installed {
		if !Digest.MatchString(s) {
			return false
		}
	}
	seen := map[string]bool{}
	for _, m := range v.Offers {
		if !m.Valid() || seen[m.Name] {
			return false
		}
		seen[m.Name] = true
	}
	s := v.Status
	return s == nil || (Name.MatchString(s.ID) && s.Done >= 0 && s.Reused >= 0 && s.Reused <= s.Done && len(s.Message) <= 512 && slices.Contains([]string{"checking", "downloading", "verifying", "draining", "complete", "failed"}, s.State))
}

type Request struct {
	Source  string   `json:"source"`
	Target  string   `json:"target"`
	Bundles []string `json:"bundles"` // immutable manifest IDs
}

type Deployment struct {
	Request
	Status
	Resource  string   `json:"resource"`
	Names     []string `json:"names"`
	Pipelines []string `json:"pipelines"`
	Total     int64    `json:"total"`
}

func (d Deployment) Active() bool {
	return d.State != "complete" && d.State != "failed" && d.State != "cancelled"
}

type Grant struct {
	Token   string   `json:"token"`
	Target  string   `json:"target"`
	Bundles []string `json:"bundles"`
}

type Pull struct {
	ID        string     `json:"id"`
	Source    string     `json:"source"`
	Resource  string     `json:"resource"`
	Endpoint  string     `json:"endpoint"`
	Token     string     `json:"token"`
	Manifests []Manifest `json:"manifests"`
}

type Control struct {
	Grants   []Grant `json:"grants,omitempty"`
	Pull     *Pull   `json:"pull,omitempty"`
	Activate string  `json:"activate,omitempty"`
}
