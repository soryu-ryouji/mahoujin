package httpjob

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"mahoujin/contracts/model"
	"mahoujin/contracts/provider"
)

func TestSubmitAndCancellationRequireConfirmation(t *testing.T) {
	for _, tc := range []struct {
		status          int
		body            string
		safe, cancelled bool
	}{
		{429, "", true, false}, {503, "", false, false}, {200, `{"status":"running"}`, false, false},
		{200, `{"status":"cancelled"}`, false, true}, {200, `{"id":"../unsafe"}`, false, false},
	} {
		func() {
			backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(tc.status); io.WriteString(w, tc.body) }))
			defer backend.Close()
			c := Definition(backend.URL, "").Driver
			node := model.Node{BaseURL: backend.URL}
			id, err := c.Submit(t.Context(), node, model.Pipeline{}, []byte("{}"), "jid")
			if err == nil || id != "" || provider.IsSafe(err) != tc.safe {
				t.Fatalf("unexpected submission classification: %d %s %v", tc.status, id, err)
			}
			if ok := c.Cancel(t.Context(), node, "job") == nil; ok != tc.cancelled {
				t.Fatalf("unexpected cancellation for %+v", tc)
			}
		}()
	}
}
func TestRejectRedirectAndWrongEndpoint(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Error("followed redirect") }))
	defer target.Close()
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, target.URL, 307) }))
	defer origin.Close()
	c := Definition(origin.URL, "private").Driver
	for _, url := range []string{target.URL, origin.URL} {
		if c.Check(t.Context(), model.Node{BaseURL: url}) == nil {
			t.Error("untrusted target")
		}
	}
}
