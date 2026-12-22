package api

import (
	"encoding/json"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/coder/websocket"

	"mahoujin/server/internal/model"
	"mahoujin/server/internal/store"
)

func TestJobProgressThroughWorker(t *testing.T) {
	clientID := make(chan string, 1)
	finish := make(chan struct{})
	download := make(chan struct{})
	app := newAgentAPI(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/system_stats":
			io.WriteString(w, `{}`)
		case "/prompt":
			var body struct {
				ClientID string `json:"client_id"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			clientID <- body.ClientID
			io.WriteString(w, `{"prompt_id":"remote"}`)
		case "/ws":
			conn, err := websocket.Accept(w, r, nil)
			if err != nil {
				t.Error(err)
				return
			}
			defer conn.CloseNow()
			select {
			case id := <-clientID:
				if id == "" || r.URL.Query().Get("clientId") != id {
					t.Errorf("socket clientId does not match /prompt: %s vs %s", r.URL.RawQuery, id)
				}
			case <-t.Context().Done():
				return
			}
			conn.Write(t.Context(), websocket.MessageBinary, []byte("preview"))
			for _, msg := range []string{
				`{"type":"executing","data":{"node":"1"}}`,
				`{"type":"progress","data":{"prompt_id":"remote","node":"1","value":4,"max":10}}`,
				`{"type":"progress","data":{"prompt_id":"another","node":"2","value":10,"max":10}}`,
			} {
				if err := conn.Write(t.Context(), websocket.MessageText, []byte(msg)); err != nil {
					t.Error(err)
					return
				}
			}
			<-conn.CloseRead(t.Context()).Done()
		case "/history/remote":
			select {
			case <-finish:
				io.WriteString(w, `{"remote":{"status":{"completed":true},"outputs":{"2":{"images":[{"filename":"result.png"}]}}}}`)
			default:
				io.WriteString(w, `{}`)
			}
		case "/queue":
			io.WriteString(w, `{"queue_running":[[0,"remote"]],"queue_pending":[]}`)
		case "/view":
			select {
			case <-download:
				io.WriteString(w, "png")
			case <-r.Context().Done():
			}
		default:
			http.NotFound(w, r)
		}
	}, testDefinition(t, `{"name":"image","kind":"image","provider":"comfyui","config":{"workflow":{"1":{"class_type":"KSampler","inputs":{"text":"{{prompt}}"}}}}}`))
	if err := app.scheduler.CheckNode(t.Context(), store.NodeID("client-a", "comfyui")); err != nil {
		t.Fatal(err)
	}
	created := performRequestWithKey(app, "POST", "/api/v1/jobs", `{"pipeline":"image","input":{"prompt":"test"}}`, "secret", "progress")
	assertStatus(t, created, http.StatusAccepted)
	var job model.Job
	if err := json.Unmarshal(created.Body.Bytes(), &job); err != nil {
		t.Fatal(err)
	}
	waitFor := func(stage string) model.Job {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for {
			reply := performRequest(app, "GET", "/api/v1/jobs/"+job.ID, "", "secret")
			var current model.Job
			if err := json.Unmarshal(reply.Body.Bytes(), &current); err != nil {
				t.Fatal(err)
			}
			if current.Status.Terminal() || (current.Progress != nil && current.Progress.Stage == stage) {
				return current
			}
			if time.Now().After(deadline) {
				t.Fatalf("waiting for %s: %s", stage, reply.Body.String())
			}
			time.Sleep(25 * time.Millisecond)
		}
	}
	active := waitFor("executing")
	p := active.Progress
	if active.Status != model.JobRunning || p == nil || p.Node != "1" || p.NodeType != "KSampler" || p.Value != 4 || p.Max != 10 || p.UpdatedAt.IsZero() {
		t.Fatalf("progress = %+v, status = %s, error = %s", p, active.Status, active.Error)
	}
	list := performRequest(app, "GET", "/api/v1/jobs?status=running", "", "secret")
	var page struct{ Items []model.Job }
	if err := json.Unmarshal(list.Body.Bytes(), &page); err != nil || len(page.Items) != 1 || page.Items[0].Progress == nil || *page.Items[0].Progress != *p {
		t.Fatalf("unexpected list: %s", list.Body.String())
	}
	close(finish)
	if saving := waitFor("saving"); saving.Progress == nil || saving.Progress.Max != 0 || saving.Progress.Node != "" {
		t.Fatalf("stale steps during download: %+v", saving.Progress)
	}
	close(download)
	if done := waitFor(""); done.Status != model.JobSucceeded || done.Progress != nil || len(done.Artifacts) != 1 {
		t.Fatalf("unexpected final state: %+v", done)
	}
}
