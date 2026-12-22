package release

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"
)

func TestNewer(t *testing.T) {
	for _, tc := range []struct {
		to, from string
		ok       bool
	}{
		{"1.10.0", "1.9.99", true}, {"1.0.0", "1.0.0", false}, {"1.0.1", "2.0.0", false},
		{"0.0.1", "0.0.0", true}, {"01.0.1", "0.0.1", false}, {"../2", "0.0.1", false}, {"1.1.0", "", false},
	} {
		if Newer(tc.to, tc.from) != tc.ok {
			t.Error(tc)
		}
	}
}

func TestManifestAndPayload(t *testing.T) {
	const platform = "windows-amd64"
	m := Manifest{Version: "1.0.1", Platform: platform, Size: 3, SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte("abc")))}
	if err := m.Verify(platform, "1.0.0"); err != nil {
		t.Fatal(err)
	}
	if m.Verify(platform, "1.0.1") == nil || m.Verify(platform, "2.0.0") == nil || m.Verify("linux-amd64", "1.0.0") == nil {
		t.Fatal("downgrade or platform mismatch")
	}
	for _, change := range []func(*Manifest){
		func(c *Manifest) { c.Size = 0 }, func(c *Manifest) { c.Size = MaxSize + 1 },
		func(c *Manifest) { c.SHA256 = strings.Repeat("a", 63) },
		func(c *Manifest) { c.Platform = "../anything" }, func(c *Manifest) { c.Version = "2.3" },
	} {
		bad := m
		change(&bad)
		if bad.Verify(platform, "1.0.0") == nil {
			t.Fatal("accepted invalid manifest")
		}
	}
	for _, body := range []string{"abc", "ab", "abcd", "aaa"} {
		if err := m.CopyVerified(io.Discard, strings.NewReader(body)); (err == nil) != (body == "abc") {
			t.Errorf("copy %q: %v", body, err)
		}
	}
}

func TestLegacyManifest(t *testing.T) {
	m := Manifest{Version: "1.0.2", Platform: "windows-amd64", Size: 3, SHA256: strings.Repeat("a", 64)}
	data, err := json.Marshal(m)
	if err != nil || strings.Contains(string(data), "signature") {
		t.Fatal("new releases must omit the obsolete field", err)
	}
	for _, signature := range []string{"", "unverified"} {
		legacy := fmt.Sprintf(`%s,"signature":%q}`, data[:len(data)-1], signature)
		var decoded Manifest
		if err := json.Unmarshal([]byte(legacy), &decoded); err != nil || decoded.Valid() != (signature == "") {
			t.Fatal("unexpected legacy manifest handling", err)
		}
	}
}
