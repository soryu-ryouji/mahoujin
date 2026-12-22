package bundle

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

const HeartbeatPath = "/api/v1/client/heartbeat"

// Profile is a closed set of settings, not an endpoint, shell command or
// executable path. Portable refers to an archive in this catalog. Launching
// it requires an assigned runtime matching the Server's pinned digest.
type Profile struct {
	ID          string   `toml:"id" json:"id"`
	Name        string   `toml:"name" json:"name"`
	Provider    string   `toml:"provider" json:"provider"`
	Port        int      `toml:"port" json:"port"`
	Kinds       []string `toml:"kinds" json:"kinds"`
	AllowUpload bool     `toml:"allow_file_upload" json:"allowFileUpload"`
	Portable    string   `toml:"portable" json:"portable,omitempty"`
	// Derived from catalog files, never configured a second time on the client.
	RuntimeSHA256 string     `toml:"-" json:"runtimeSha256,omitempty"`
	PluginPins    PluginPins `toml:"-" json:"pluginPins,omitempty"`
}

func DefaultProfile() Profile {
	return Profile{ID: "comfyui-main", Name: "ComfyUI", Provider: "comfyui", Port: 8188, Kinds: []string{"image", "3d", "audio"}, AllowUpload: true}
}

func (p Profile) Valid() bool {
	if !Name.MatchString(p.ID) || strings.TrimSpace(p.Name) == "" || len([]rune(p.Name)) > 100 || p.Provider != "comfyui" || p.Port < 1024 || p.Port > 65535 || len(p.Kinds) == 0 || (p.Portable != "" && !RuntimePath(p.Portable)) {
		return false
	}
	if !p.PluginPins.Valid() || p.RuntimeSHA256 != "" && (p.Portable == "" || !Digest.MatchString(p.RuntimeSHA256)) {
		return false
	}
	for i, k := range p.Kinds {
		if (k != "image" && k != "3d" && k != "audio") || slices.Contains(p.Kinds[:i], k) {
			return false
		}
	}
	return true
}

func (p Profile) Digest() string {
	data, _ := json.Marshal(p)
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

// Bootstrap authorizes restoring exactly one last confirmed assignment (or
// an in-flight activation). Neither the client's cache nor the latest offers
// are a source of desired state. A fresh challenge prevents replay at boot.
type Bootstrap struct {
	Profile    Profile  `json:"profile"`
	Assigned   []string `json:"assigned,omitempty"`
	Activating []string `json:"activating,omitempty"`
	Proof      string   `json:"proof"`
}

// The v1 checksums bind messages to a particular heartbeat. They do not
// authenticate the Server; use a trusted network or HTTPS for that.
func (b Bootstrap) ExpectedProof(client, nonce string) string {
	b.Proof = ""
	data, _ := json.Marshal(b)
	return fieldDigest("agent-bootstrap", client, nonce, string(data))
}

func (b Bootstrap) Verify(client, nonce string) bool {
	return b.Profile.Valid() && Digest.MatchString(nonce) && b.Proof == b.ExpectedProof(client, nonce)
}

func (c Control) ExpectedProof(client, nonce string) string {
	c.Proof = ""
	data, _ := json.Marshal(c)
	return fieldDigest("agent-control", client, nonce, string(data))
}

func (c Control) Verify(client, nonce string) bool {
	return Digest.MatchString(nonce) && c.Proof == c.ExpectedProof(client, nonce)
}

func ReportProof(client, host, worker, nonce string, inv *Inventory) string {
	data, _ := json.Marshal(inv)
	return fieldDigest("agent-report", client, host, worker, nonce, string(data))
}

func SameIDs(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	x, y := slices.Clone(a), slices.Clone(b)
	slices.Sort(x)
	slices.Sort(y)
	return slices.Equal(x, y)
}
