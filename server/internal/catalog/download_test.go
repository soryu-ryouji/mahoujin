package catalog

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func partialResponse(r *http.Request, contentRange, body string) *http.Response {
	return &http.Response{
		Request: r, StatusCode: http.StatusPartialContent,
		Header:        http.Header{"Content-Range": {contentRange}},
		ContentLength: -1, Body: io.NopCloser(strings.NewReader(body)),
	}
}

func TestResumeInterruptedAlias(t *testing.T) {
	const body = "abcdefghij"
	a, b := modelSource("first.gguf", body), modelSource("other/second.gguf", body)
	c := testFileCatalog(t, a, b)
	first := filepath.Join(c.dir, a.Path)
	if err := os.WriteFile(first+".part", []byte(body[:2]), 0600); err != nil {
		t.Fatal(err)
	}
	hits := 0
	c.http.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		hits++
		switch r.Header.Get("Range") {
		case "bytes=2-":
			// Short chunked response with a clean EOF: keep the new prefix.
			return partialResponse(r, "bytes 2-9/10", body[2:5]), nil
		case "bytes=5-":
			return partialResponse(r, "bytes 5-9/10", body[5:]), nil
		default:
			t.Fatalf("unexpected Range %q", r.Header.Get("Range"))
			return nil, nil
		}
	})
	if _, err := c.cache(t.Context(), a); err == nil || !strings.Contains(err.Error(), "保留分片") {
		t.Fatal("expected incomplete response", err)
	}
	if _, err := os.Stat(first); !os.IsNotExist(err) {
		t.Fatal("published incomplete file", err)
	}
	for _, s := range []source{b, a} {
		if _, err := c.cache(t.Context(), s); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(c.dir, s.Path+".part")); !os.IsNotExist(err) {
			t.Fatal("left a redundant part", err)
		}
	}
	if hits != 2 || !sameFile(c.verified[a.Path], c.verified[b.Path]) {
		t.Fatal("expected one resumed download shared via hard links", hits)
	}
}

func TestRejectInvalidRangeBeforeWriting(t *testing.T) {
	for _, tc := range []struct {
		header string
		length int64
	}{
		{"bytes 1-4/5", 4},
		{"bytes 2-4/5 trailing", 3},
		{"bytes 2-4/5", 2},
	} {
		s := modelSource("test.gguf", "abcde")
		c := testFileCatalog(t, s)
		part := filepath.Join(c.dir, s.Path+".part")
		if err := os.WriteFile(part, []byte("ab"), 0600); err != nil {
			t.Fatal(err)
		}
		c.http.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
			res := partialResponse(r, tc.header, "cde")
			res.ContentLength = tc.length
			return res, nil
		})
		if _, err := c.cache(t.Context(), s); err == nil {
			t.Fatal("accepted inconsistent range", tc)
		}
		if got, err := os.ReadFile(part); err != nil || string(got) != "ab" {
			t.Fatal("damaged partial file", tc, err)
		}
	}
}

func TestRangeFallbackProtectsReplacedPart(t *testing.T) {
	for _, code := range []int{http.StatusOK, http.StatusPartialContent, http.StatusRequestedRangeNotSatisfiable} {
		s := modelSource("test.gguf", "abcde")
		c := testFileCatalog(t, s)
		part := filepath.Join(c.dir, s.Path+".part")
		if err := os.WriteFile(part, []byte("ab"), 0600); err != nil {
			t.Fatal(err)
		}
		c.http.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
			if err := os.Rename(part, part+".old"); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(part, []byte("xy"), 0600); err != nil {
				t.Fatal(err)
			}
			res := partialResponse(r, "bytes 2-4/5", "cde")
			res.StatusCode = code
			if code == http.StatusRequestedRangeNotSatisfiable {
				res.Header.Set("Content-Range", "bytes */2")
			}
			return res, nil
		})
		if _, err := c.cache(t.Context(), s); err == nil {
			t.Fatal("accepted a replaced part", code)
		}
		if got, err := os.ReadFile(part); err != nil || string(got) != "xy" {
			t.Fatal("modified a replaced part", code, err)
		}
	}
}

func TestResumeNeverModifiesHardLinkedFile(t *testing.T) {
	s := modelSource("weight.gguf", "abcde")
	c := testFileCatalog(t, s)
	original := filepath.Join(c.dir, "original")
	if err := os.WriteFile(original, []byte("ab"), 0600); err != nil {
		t.Fatal(err)
	}
	part := filepath.Join(c.dir, s.Path+".part")
	if err := os.Link(original, part); err != nil {
		t.Fatal(err)
	}
	c.http.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		return partialResponse(r, "bytes 2-4/5", "cde"), nil
	})
	if _, err := c.cache(t.Context(), s); err == nil || !strings.Contains(err.Error(), "硬链接") {
		t.Fatal("accepted shared partial file", err)
	}
	for _, name := range []string{part, original} {
		if got, err := os.ReadFile(name); err != nil || string(got) != "ab" {
			t.Fatal("modified original file via partial download", name, err)
		}
	}
}
