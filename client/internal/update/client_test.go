package update

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"mahoujin/contracts/release"
)

func TestDownloadAndWaitForRestartPermission(t *testing.T) {
	key, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	data := []byte("test")
	m := release.Manifest{Version: "3.2.1", Platform: platform, Size: int64(len(data)), SHA256: fmt.Sprintf("%x", sha256.Sum256(data))}
	m.Sign(priv)
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Header.Get("Authorization") != "Bearer secret" || r.URL.Path != release.DownloadPath+platform+"/"+m.SHA256 {
			t.Error("unexpected download request")
		}
		w.Write(data)
	}))
	defer server.Close()
	c := &Client{key: key, root: t.TempDir(), status: release.Status{Version: Version, Platform: platform, State: "idle"}, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	defer c.Close()
	if err = os.WriteFile(filepath.Join(c.root, binary("updater")), nil, 0600); err != nil {
		t.Fatal(err)
	}
	advance := func(target *release.Manifest, ready bool) {
		t.Helper()
		restart, err := c.Advance(t.Context(), server.URL, "secret", target, ready)
		if err != nil || restart {
			t.Fatalf("unexpected restart: %v, %v", restart, err)
		}
	}
	bad := m
	bad.Version = "3.2.2"
	advance(&bad, true)
	if c.Status().State != "failed" || calls.Load() != 0 {
		t.Fatal("accepted tampered manifest")
	}
	advance(&m, true)
	deadline := time.Now().Add(3 * time.Second)
	for c.Status().State == "downloading" && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
		advance(&m, true) // A stale permission must not be used for a new drain.
	}
	if c.Status().State != "draining" || calls.Load() != 1 {
		t.Fatal(c.Status())
	}
	advance(&m, false)
	if c.Status().State != "draining" {
		t.Fatal("busy client did not wait")
	}
	dir := c.stage
	advance(nil, true) // operator withdraws the release
	if _, err = os.Stat(dir); !os.IsNotExist(err) || c.Status().State != "idle" {
		t.Fatal("did not cancel staged update")
	}
}

func TestDownloadRejectsRedirectAndTamperedFile(t *testing.T) {
	_, key, _ := ed25519.GenerateKey(rand.Reader)
	m := release.Manifest{Version: "1.0.0", Platform: platform, Size: 3, SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte("abc")))}
	m.Sign(key)
	for _, redirect := range []bool{true, false} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/another" {
				t.Error("redirect followed")
			}
			if redirect {
				http.Redirect(w, r, "/another", http.StatusFound)
				return
			}
			w.Write([]byte("bad"))
		}))
		var progress atomic.Int64
		err := download(context.Background(), server.URL, "secret", m, filepath.Join(t.TempDir(), "candidate"), &progress)
		server.Close()
		if err == nil {
			t.Error("download should fail")
		}
	}
}

func TestTrialRejectsUnexpectedVersion(t *testing.T) {
	// Re-execute the test binary as the candidate. It can start and signal
	// readiness, but its embedded version does not match the signed release.
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if stage := os.Getenv(trialEnv); stage != "" {
		if err := confirmTrial(t.Context(), filepath.Join(filepath.Dir(exe), "updates", stage)); err != nil {
			t.Fatal(err)
		}
		return
	}
	root := t.TempDir()
	candidate := filepath.Join(root, binary("mahoujin-client"))
	if err = copyFile(exe, candidate, nil); err != nil {
		t.Fatal(err)
	}
	p := plan{Stage: "attempt-test", Manifest: release.Manifest{Version: "2.0.0"}, Args: []string{"-test.run=^TestTrialRejectsUnexpectedVersion$"}}
	if err = os.MkdirAll(filepath.Join(root, "updates", p.Stage), 0700); err != nil {
		t.Fatal(err)
	}
	if err = trial(candidate, p); err == nil || !strings.Contains(err.Error(), "版本与清单不符") {
		t.Fatalf("wrong trial outcome: %v", err)
	}
}
