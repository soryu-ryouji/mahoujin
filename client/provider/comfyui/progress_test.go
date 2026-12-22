package comfyui

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/coder/websocket"

	"mahoujin/contracts/model"
	"mahoujin/contracts/provider"
)

func TestProgressUsesOnlyCurrentPromptAndNode(t *testing.T) {
	current := provider.Progress{Node: "4", Value: 3, Max: 5}
	for _, tc := range []struct {
		msg  string
		want provider.Progress
	}{
		{`{"type":"executing","data":{"node":"8","prompt_id":"p"}}`, provider.Progress{Node: "8"}},
		{`{"type":"executing","data":{"node":"4"}}`, provider.Progress{Node: "4"}},
		{`{"type":"executing","data":{"node":null,"prompt_id":"p"}}`, provider.Progress{}},
		{`{"type":"progress","data":{"value":0,"max":8,"prompt_id":"p"}}`, provider.Progress{Node: "4", Max: 8}},
		{`{"type":"progress","data":{"node":"5","value":0.5,"max":1,"prompt_id":"p"}}`, provider.Progress{Node: "5", Value: 0.5, Max: 1}},
	} {
		if p, ok := parseProgress([]byte(tc.msg), "p", current); !ok || p != tc.want {
			t.Errorf("%s: got %+v ok=%v", tc.msg, p, ok)
		}
	}
	for _, msg := range []string{
		`invalid`,
		`{"type":"execution_error","data":{"prompt_id":"p"}}`,
		`{"type":"executing","data":{"node":"5","prompt_id":"other"}}`,
		`{"type":"progress","data":{"value":2,"max":3}}`,
		`{"type":"progress","data":{"prompt_id":"p","max":3}}`,
		`{"type":"progress","data":{"prompt_id":"p","value":0,"max":0}}`,
		`{"type":"progress","data":{"prompt_id":"p","value":-1,"max":3}}`,
		`{"type":"progress","data":{"prompt_id":"p","value":4,"max":3}}`,
	} {
		if p, ok := parseProgress([]byte(msg), "p", current); ok {
			t.Errorf("accepted %s as %+v", msg, p)
		}
	}
}

func TestWaitSurvivesMissingOrDroppedProgressSocket(t *testing.T) {
	for _, mode := range []string{"unsupported", "dropped"} {
		t.Run(mode, func(t *testing.T) {
			ready := make(chan struct{})
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/ws":
					if mode == "unsupported" {
						http.NotFound(w, r)
					} else if conn, err := websocket.Accept(w, r, nil); err != nil {
						t.Error(err)
					} else {
						conn.CloseNow()
					}
					close(ready)
				case "/history/p":
					select {
					case <-ready:
						io.WriteString(w, `{"p":{"status":{"completed":true},"outputs":{"5":{"images":[{"filename":"ok.png"}]}}}}`)
					default:
						io.WriteString(w, `{}`)
					}
				case "/queue":
					io.WriteString(w, `{"queue_pending":[],"queue_running":[[0,"p"]]}`)
				default:
					t.Errorf("unexpected %s", r.URL)
				}
			}))
			defer srv.Close()
			client := &Client{HTTPClient: srv.Client(), PollInterval: 10 * time.Millisecond}
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			ctx = provider.WithProgress(ctx, "job", func(p provider.Progress) { t.Errorf("unexpected progress %+v", p) })
			artifacts, err := client.Wait(ctx, model.Node{BaseURL: srv.URL}, "p")
			if err != nil || len(artifacts) != 1 || artifacts[0].Name != "ok.png" {
				t.Fatalf("artifacts=%+v, err=%v", artifacts, err)
			}
		})
	}
}
