package catalog

import (
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func modelSource(name, data string) source {
	return source{
		URL:    "https://huggingface.co/org/repo/resolve/main/weight.gguf",
		Path:   "models/vae/" + name,
		SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(data))),
	}
}

func testFileCatalog(t *testing.T, files ...source) *Catalog {
	t.Helper()
	c := &Catalog{dir: t.TempDir(), http: downloadClient()}
	for _, s := range files {
		c.cfg.bundles = append(c.cfg.bundles, pack{Files: []source{s}})
	}
	if err := c.prepareFiles(); err != nil {
		t.Fatal(err)
	}
	c.http.Transport = roundTrip(func(*http.Request) (*http.Response, error) {
		t.Fatal("unexpected upstream request")
		return nil, nil
	})
	return c
}

func TestManualImportAndAliases(t *testing.T) {
	const data = "existing model"
	a, b := modelSource("first.gguf", data), modelSource("second.gguf", data)
	c := testFileCatalog(t, a, b, a)
	first, second := filepath.Join(c.dir, a.Path), filepath.Join(c.dir, b.Path)
	if err := os.WriteFile(second, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	for _, s := range []source{a, b} {
		if n, err := c.cache(t.Context(), s); err != nil || n != int64(len(data)) {
			t.Fatal(n, err)
		}
	}
	one, err := os.Stat(first)
	if err != nil {
		t.Fatal(err)
	}
	two, err := os.Stat(second)
	if err != nil || !os.SameFile(one, two) {
		t.Fatal("manual import did not satisfy earlier alias", err)
	}
	if err := os.Remove(first); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(first, []byte("my local version"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := c.cache(t.Context(), a); err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Fatal("expected digest conflict", err)
	}
	if got, err := os.ReadFile(first); err != nil || string(got) != "my local version" {
		t.Fatal("overwrote manual import", err)
	}
}

func TestCorrectedImportInvalidatesMismatch(t *testing.T) {
	s := modelSource("manual.gguf", "good")
	c := testFileCatalog(t, s)
	name := filepath.Join(c.dir, s.Path)
	if err := os.WriteFile(name, []byte("oops"), 0600); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := c.cache(t.Context(), s); err == nil || !strings.Contains(err.Error(), "未覆盖") {
			t.Fatal("did not preserve mismatching import", err)
		}
	}
	// A replacement can have exactly the same size and timestamp.
	old, err := os.Stat(name)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(name, name+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte("good"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(name, old.ModTime(), old.ModTime()); err != nil {
		t.Fatal(err)
	}
	if _, err := c.cache(t.Context(), s); err != nil {
		t.Fatal("did not recheck replacement", err)
	}
}

func TestRejectConflictingServerPaths(t *testing.T) {
	for _, other := range []source{
		modelSource("one.gguf", "different"),
		modelSource("ONE.gguf", "different"),
		modelSource("ONE.gguf", "original"),
		modelSource("one.gguf/sub.gguf", "nested"),
		modelSource("one.gguf.part/sub.gguf", "nested"),
	} {
		c := &Catalog{dir: t.TempDir()}
		c.cfg.bundles = []pack{{Files: []source{modelSource("one.gguf", "original")}}, {Files: []source{other}}}
		if err := c.prepareFiles(); err == nil || !strings.Contains(err.Error(), "冲突") {
			t.Fatalf("expected path collision for %s: %v", other.Path, err)
		}
	}
}

func TestPipelineCannotOccupyAssetOrPart(t *testing.T) {
	s := modelSource("one.gguf", "original")
	for _, name := range []string{s.Path, s.Path + ".PART", s.Path + ".part/demo.json"} {
		c := &Catalog{dir: filepath.Join(t.TempDir(), "assets")}
		c.cfg.bundles = []pack{{Files: []source{s}}, {Pipelines: []string{name}}}
		if err := c.prepareFiles(); err == nil || !strings.Contains(err.Error(), "冲突") {
			t.Fatalf("expected pipeline conflict for %s: %v", name, err)
		}
		if _, err := os.Stat(c.dir); !os.IsNotExist(err) {
			t.Fatal("created directories before validating all paths", err)
		}
	}
}

func TestCacheRefusesSymlinkParent(t *testing.T) {
	s := modelSource("file.gguf", "test")
	c := testFileCatalog(t, s)
	parent := filepath.Dir(filepath.Join(c.dir, s.Path))
	if err := os.Remove(parent); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), parent); err != nil {
		t.Skip("symlinks unavailable", err)
	}
	if _, err := c.cache(t.Context(), s); err == nil {
		t.Fatal("accepted linked directory")
	}
}

func TestDownloadDoesNotReplaceConcurrentImport(t *testing.T) {
	const body = "downloaded"
	s := modelSource("weight.gguf", body)
	c := testFileCatalog(t, s)
	final := filepath.Join(c.dir, s.Path)
	c.http.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		if err := os.WriteFile(final, []byte("user data"), 0600); err != nil {
			t.Fatal(err)
		}
		return &http.Response{Request: r, StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	if _, err := c.cache(t.Context(), s); err == nil || !strings.Contains(err.Error(), "未覆盖") {
		t.Fatal("did not report concurrent import conflict", err)
	}
	if got, err := os.ReadFile(final); err != nil || string(got) != "user data" {
		t.Fatal("replaced concurrent import", err)
	}
	if err := os.Remove(final); err != nil {
		t.Fatal(err)
	}
	// Removing the conflict must allow offline publication of the verified part.
	c.http.Transport = roundTrip(func(*http.Request) (*http.Response, error) {
		t.Fatal("downloaded the complete part twice")
		return nil, nil
	})
	if _, err := c.cache(t.Context(), s); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(final); err != nil || string(got) != body {
		t.Fatal("did not recover completed part", err)
	}
}

func TestRecoverLinkedPartWithoutDeletingIndependentFiles(t *testing.T) {
	const data = "model"
	s := modelSource("recovered.gguf", data)
	c := testFileCatalog(t, s)
	path := filepath.Join(c.dir, s.Path)
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(path, path+".part"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.localSize(t.Context(), s); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path + ".part"); !os.IsNotExist(err) {
		t.Fatal("redundant link left behind", err)
	}
	if err := os.WriteFile(path+".part", []byte("other"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := c.localSize(t.Context(), s); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(path + ".part"); err != nil || string(got) != "other" {
		t.Fatal("removed unrelated file", err)
	}
}

func TestMatchingConcurrentImportWins(t *testing.T) {
	const body = "valid model"
	s := modelSource("weight.gguf", body)
	c := testFileCatalog(t, s)
	final := filepath.Join(c.dir, s.Path)
	c.http.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		if err := os.WriteFile(final, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Link(final, final+".original"); err != nil {
			t.Fatal(err)
		}
		return &http.Response{Request: r, StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	if _, err := c.cache(t.Context(), s); err != nil {
		t.Fatal(err)
	}
	original, err := os.Stat(final + ".original")
	if err != nil || !sameFile(original, c.verified[s.Path]) {
		t.Fatal("matching import was not reused", err)
	}
	if _, err := os.Stat(final + ".part"); !os.IsNotExist(err) {
		t.Fatal("left a redundant verified part", err)
	}
}
