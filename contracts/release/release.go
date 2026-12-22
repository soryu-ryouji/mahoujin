// Package release defines the manifest distributed by the configured Server
// and verifies the platform, version, size and digest of Client updates.
package release

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const MaxSize = 128 << 20
const DownloadPath = "/api/v1/client/updates/"

var platformRE = regexp.MustCompile(`^(windows|linux|darwin)-(amd64|arm64|386|arm)$`)
var versionRE = regexp.MustCompile(`^(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})$`)
var hashRE = regexp.MustCompile(`^[0-9a-f]{64}$`)

func ValidPlatform(s string) bool { return platformRE.MatchString(s) }

func ValidVersion(s string) bool { return versionRE.MatchString(s) }

func Newer(target, current string) bool {
	if !ValidVersion(target) || !ValidVersion(current) {
		return false
	}
	a, b := strings.Split(target, "."), strings.Split(current, ".")
	for i := range a {
		x, _ := strconv.Atoi(a[i])
		y, _ := strconv.Atoi(b[i])
		if x != y {
			return x > y
		}
	}
	return false
}

type Status struct {
	Version  string `json:"version"`
	Platform string `json:"platform"`
	State    string `json:"state"`
	Target   string `json:"target,omitempty"`
	Progress int    `json:"progress,omitempty"`
	Message  string `json:"message,omitempty"`
}

func (s Status) Valid() bool {
	return ValidPlatform(s.Platform) && ValidVersion(s.Version) && (s.Target == "" || ValidVersion(s.Target)) &&
		s.Progress >= 0 && s.Progress <= 100 && len(s.Message) <= 512 &&
		slices.Contains([]string{"disabled", "idle", "downloading", "draining", "verifying", "failed", "rolled_back"}, s.State)
}

func (s Status) Paused() bool { return s.State == "draining" || s.State == "verifying" }

type Manifest struct {
	Version  string `json:"version"`
	Platform string `json:"platform"`
	Size     int64  `json:"size"`
	SHA256   string `json:"sha256"`
	// Old manifests included an empty field. Never silently accept a signed
	// release when there is no configured authority to verify it.
	LegacySignature string `json:"signature,omitempty"`
}

func (m Manifest) Valid() bool {
	return m.LegacySignature == "" && ValidVersion(m.Version) && ValidPlatform(m.Platform) && m.Size > 0 && m.Size <= MaxSize && hashRE.MatchString(m.SHA256)
}

func (m Manifest) Verify(platform, current string) error {
	if !m.Valid() || m.Platform != platform || !Newer(m.Version, current) {
		return errors.New("更新清单的平台、版本或文件信息不符合要求")
	}
	return nil
}

func (m Manifest) CopyVerified(dst io.Writer, src io.Reader) error {
	if !m.Valid() {
		return errors.New("无效的更新清单")
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(dst, h), io.LimitReader(src, m.Size+1))
	if err != nil {
		return err
	}
	if n != m.Size || hex.EncodeToString(h.Sum(nil)) != m.SHA256 {
		return errors.New("更新文件大小或 SHA-256 校验失败")
	}
	return nil
}

func ReadManifest(path string) (Manifest, error) {
	var m Manifest
	f, err := os.Open(path)
	if err != nil {
		return m, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 4097))
	if err != nil {
		return m, err
	}
	if len(b) > 4096 || json.Unmarshal(b, &m) != nil || !m.Valid() {
		return Manifest{}, errors.New("无效的 Client 更新清单")
	}
	return m, nil
}
