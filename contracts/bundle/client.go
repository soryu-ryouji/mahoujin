package bundle

import (
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

const HeartbeatPath = "/api/v1/client/heartbeat"

// Profile is a closed set of settings, not an endpoint, shell command or
// executable path. Portable refers to an archive in this catalog. Launching
// it requires an assigned runtime and a trusted Server signing key.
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
	Signature  string   `json:"signature,omitempty"`
}

// The agent-prefixed signature domains are part of the v1 wire protocol.
func (b Bootstrap) Sign(key []byte, client, nonce string) string {
	b.Proof, b.Signature = "", ""
	data, _ := json.Marshal(b)
	return MAC(key, "agent-bootstrap", client, nonce, string(data))
}
func (b Bootstrap) Verify(key []byte, client, nonce string, public ed25519.PublicKey) bool {
	return verifySignature(public, b.Proof, b.Signature) && b.Profile.Valid() && Digest.MatchString(nonce) && hmac.Equal([]byte(b.Proof), []byte(b.Sign(key, client, nonce)))
}

func (c Control) Sign(key []byte, client, nonce string) string {
	c.Proof, c.Signature = "", ""
	data, _ := json.Marshal(c)
	return MAC(key, "agent-control", client, nonce, string(data))
}

func (c Control) Verify(key []byte, client, nonce string, public ed25519.PublicKey) bool {
	return verifySignature(public, c.Proof, c.Signature) && Digest.MatchString(nonce) && hmac.Equal([]byte(c.Proof), []byte(c.Sign(key, client, nonce)))
}

// The sync key is shared by the LAN. Only the Server holds the private
// key that authorizes code. Sign the domain-separated, challenge-bound MAC.
func SignProof(key ed25519.PrivateKey, proof string) string {
	if len(key) == 0 {
		return ""
	}
	return base64.StdEncoding.EncodeToString(ed25519.Sign(key, []byte("mahoujin-agent\n"+proof)))
}

func verifySignature(key ed25519.PublicKey, proof, signature string) bool {
	if len(key) == 0 {
		return true // Data only. No executable pins are accepted in this mode.
	}
	sig, err := base64.StdEncoding.DecodeString(signature)
	return err == nil && len(key) == ed25519.PublicKeySize && ed25519.Verify(key, []byte("mahoujin-agent\n"+proof), sig)
}

// Bind status, placement and the worker route to the same independent key as
// the plan. Host metrics and client updater telemetry are not build inputs.
func ReportProof(key []byte, client, host, worker, nonce string, inv *Inventory) string {
	data, _ := json.Marshal(inv)
	return MAC(key, "agent-report", client, host, worker, nonce, string(data))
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
