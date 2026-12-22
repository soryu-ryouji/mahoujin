package release

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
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
func TestSignedManifestAndPayload(t *testing.T) {
	key, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	const platform = "windows-amd64"
	m := Manifest{Version: "1.0.1", Platform: platform, Size: 3, SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte("abc")))}
	m.Sign(priv)
	if err = m.Verify(key, platform, "1.0.0"); err != nil {
		t.Fatal(err)
	}
	if m.Verify(key, platform, "1.0.1") == nil || m.Verify(key, platform, "2.0.0") == nil || m.Verify(key, "linux-amd64", "1.0.0") == nil {
		t.Fatal("downgrade or platform mismatch")
	}
	for _, change := range []func(*Manifest){
		func(c *Manifest) { c.Size++ }, func(c *Manifest) { c.SHA256 = strings.Repeat("a", 64) },
		func(c *Manifest) { c.Platform = "../anything" }, func(c *Manifest) { c.Version = "2.3.4" }, func(c *Manifest) { c.Signature = "invalid" },
	} {
		bad := m
		change(&bad)
		if bad.Verify(key, platform, "1.0.0") == nil {
			t.Fatal("accepted tampered manifest")
		}
	}
	for _, body := range []string{"abc", "ab", "abcd", "aaa"} {
		if err := m.CopyVerified(io.Discard, strings.NewReader(body)); (err == nil) != (body == "abc") {
			t.Errorf("copy %q: %v", body, err)
		}
	}
}

func TestUnsignedManifest(t *testing.T) {
	m := Manifest{Version: "1.0.2", Platform: "windows-amd64", Size: 3, SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte("abc")))}
	if !m.Valid() {
		t.Fatal("unsigned manifest must be valid")
	}
	if err := m.Verify(nil, "windows-amd64", "1.0.1"); err != nil {
		t.Fatal(err)
	}
}
