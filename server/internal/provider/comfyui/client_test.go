package comfyui

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"mahoujin/server/internal/model"
	"mahoujin/server/internal/provider"
)

func TestComfyUIExecutionProtocol(t *testing.T) {
	var historyReads atomic.Int32
	var submitted bool
	var downloadQuery bool
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch {
		case request.URL.Path == "/system_stats":
			writer.Write([]byte(`{"system":{"comfyui_version":"test"}}`))
		case request.URL.Path == "/prompt":
			var payload map[string]json.RawMessage
			if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
				t.Error(err)
			}
			if !bytes.Contains(payload["prompt"], []byte(`"seed":9007199254740993`)) {
				t.Errorf("seed lost precision: %s", payload["prompt"])
			}
			submitted = true
			writer.Write([]byte(`{"prompt_id":"remote-1"}`))
		case request.URL.Path == "/history/remote-1":
			if historyReads.Add(1) == 1 {
				writer.Write([]byte(`{}`))
				return
			}
			writer.Write([]byte(`{"remote-1":{"status":{"status_str":"success","completed":true},"outputs":{"9":{"images":[{"filename":"image.png","subfolder":"test","type":"output"}]}}}}`))
		case request.URL.Path == "/view":
			downloadQuery = request.URL.Query().Get("filename") == "image.png" &&
				request.URL.Query().Get("subfolder") == "test" && request.URL.Query().Get("type") == "output"
			writer.Write([]byte("png-data"))
		default:
			http.NotFound(writer, request)
		}
	}))
	defer server.Close()
	client := &Client{HTTPClient: server.Client(), PollInterval: time.Millisecond}
	node := model.Node{BaseURL: server.URL}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := client.Check(ctx, node); err != nil {
		t.Fatal(err)
	}
	pipeline := model.Pipeline{Config: []byte(`{"workflow":{"1":{"inputs":{"seed":"{{seed}}"}}}}`)}
	remoteID, err := client.Submit(ctx, node, pipeline, []byte(`{"seed":9007199254740993}`), "job-1")
	if err != nil {
		t.Fatal(err)
	}
	if !submitted || remoteID != "remote-1" {
		t.Fatalf("unexpected submission: submitted=%v remoteID=%q", submitted, remoteID)
	}
	artifacts, err := client.Wait(ctx, node, remoteID)
	if err != nil {
		t.Fatal(err)
	}
	if len(artifacts) != 1 || artifacts[0].Name != "image.png" || artifacts[0].MediaType != "image/png" {
		t.Fatalf("unexpected artifacts: %#v", artifacts)
	}
	var destination bytes.Buffer
	if err := client.Download(ctx, node, artifacts[0], &destination); err != nil {
		t.Fatal(err)
	}
	if !downloadQuery || destination.String() != "png-data" {
		t.Fatalf("unexpected download: query=%v body=%q", downloadQuery, destination.String())
	}
}

func TestComfyUIReturnsAudioArtifacts(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/history/remote-audio":
			io.WriteString(writer, `{"remote-audio":{"status":{"status_str":"success","completed":true},"outputs":{"12":{"audio":[{"filename":"sfx.flac","subfolder":"audio/sfx","type":"output"}]}}}}`)
		case "/view":
			if request.URL.Query().Get("filename") != "sfx.flac" || request.URL.Query().Get("subfolder") != "audio/sfx" {
				t.Errorf("unexpected view query: %s", request.URL.RawQuery)
			}
			io.WriteString(writer, "flac-data")
		default:
			http.NotFound(writer, request)
		}
	}))
	defer server.Close()
	client := &Client{HTTPClient: server.Client(), PollInterval: time.Millisecond}
	node := model.Node{BaseURL: server.URL}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	artifacts, err := client.Wait(ctx, node, "remote-audio")
	if err != nil {
		t.Fatal(err)
	}
	if len(artifacts) != 1 || artifacts[0].Name != "sfx.flac" || artifacts[0].MediaType != "audio/flac" {
		t.Fatalf("unexpected artifacts: %#v", artifacts)
	}
	var destination bytes.Buffer
	if err := client.Download(ctx, node, artifacts[0], &destination); err != nil {
		t.Fatal(err)
	}
	if destination.String() != "flac-data" {
		t.Fatalf("unexpected download body: %q", destination.String())
	}
}

func TestComfyUISubmitClassification(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		id     string
		reason string
		safe   bool
	}{
		{"accepted", 200, `{"prompt_id":"p1","node_errors":{}}`, "p1", "", false},
		{"partial", 200, `{"prompt_id":"p1","node_errors":{"94":{"errors":[{"message":"bad input"}]}}}`, "p1", "bad input", false},
		{"unknown", 200, `{"node_errors":{"94":{"errors":[{}]}}}`, "", "94", false},
		{"missing id", 200, `{}`, "", "prompt_id", false},
		{"rejected", 400, `{"error":"invalid prompt","node_errors":{"94":{}}}`, "", "invalid prompt", true},
		{"error with id", 400, `{"prompt_id":"p1","node_errors":{"94":{}}}`, "p1", "94", false},
		{"proxy failure", 502, `bad gateway`, "", "bad gateway", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				io.WriteString(w, tc.body)
			}))
			defer server.Close()
			client := &Client{HTTPClient: server.Client()}
			pipeline := model.Pipeline{Config: []byte(`{"workflow":{"1":{"inputs":{}}}}`)}
			id, err := client.Submit(t.Context(), model.Node{BaseURL: server.URL}, pipeline, []byte(`{}`), "job-1")
			if id != tc.id || (err == nil) != (tc.reason == "") || (err != nil && !strings.Contains(err.Error(), tc.reason)) ||
				provider.IsSafe(err) != tc.safe || provider.IsRetryable(err) || provider.IsRemoteStatus(err) {
				t.Fatalf("submit: id=%q err=%T %v", id, err, err)
			}
		})
	}
}

func TestComfyUICancelRequiresCompleteQueue(t *testing.T) {
	for _, body := range []string{`{}`, `{"queue_running":[],"queue_pending":null}`, `{"queue_running":[[1]],"queue_pending":[]}`} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			io.WriteString(w, body)
		}))
		client := &Client{HTTPClient: server.Client()}
		err := client.Cancel(t.Context(), model.Node{BaseURL: server.URL}, "p1")
		server.Close()
		if err == nil {
			t.Errorf("incomplete queue counted as confirmation: %s", body)
		}
	}
}

func TestComfyUIUploadsInputFile(t *testing.T) {
	var received struct {
		name      string
		overwrite string
		kind      string
		content   string
	}
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/upload/image" {
			http.NotFound(writer, request)
			return
		}
		file, header, err := request.FormFile("image")
		if err != nil {
			t.Errorf("form file: %v", err)
			return
		}
		defer file.Close()
		content, _ := io.ReadAll(file)
		received.name = header.Filename
		received.content = string(content)
		received.overwrite = request.FormValue("overwrite")
		received.kind = request.FormValue("type")
		io.WriteString(writer, `{"name":"mj_job-1_1.png","subfolder":"","type":"input"}`)
	}))
	defer server.Close()

	client := &Client{HTTPClient: server.Client()}
	name, err := client.UploadFile(context.Background(), model.Node{BaseURL: server.URL},
		"mj_job-1_1.png", "image/png", strings.NewReader("png-bytes"))
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	if name != "mj_job-1_1.png" {
		t.Fatalf("name = %q", name)
	}
	if received.name != "mj_job-1_1.png" || received.content != "png-bytes" || received.overwrite != "true" || received.kind != "input" {
		t.Fatalf("upload payload = %+v", received)
	}
}

func TestComfyUIReturnsRemoteFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		io.WriteString(writer, `{"remote-error":{"status":{"status_str":"error","completed":false,"messages":["bad workflow"]}}}`)
	}))
	defer server.Close()
	client := &Client{HTTPClient: server.Client(), PollInterval: time.Millisecond}
	_, err := client.Wait(context.Background(), model.Node{BaseURL: server.URL}, "remote-error")
	if err == nil || !strings.Contains(err.Error(), "bad workflow") {
		t.Fatalf("expected remote error, got %v", err)
	}
}

func TestComfyUICancel(t *testing.T) {
	for _, initialState := range []string{"pending", "running", "absent"} {
		t.Run(initialState, func(t *testing.T) {
			state := initialState
			var deleted, interrupted atomic.Bool
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				switch request.URL.Path + " " + request.Method {
				case "/queue GET":
					switch state {
					case "pending":
						io.WriteString(writer, `{"queue_running":[],"queue_pending":[[1,"remote-1"]]}`)
					case "running":
						io.WriteString(writer, `{"queue_running":[[1,"remote-1"]],"queue_pending":[]}`)
					default:
						io.WriteString(writer, `{"queue_running":[],"queue_pending":[]}`)
					}
				case "/queue POST":
					body, _ := io.ReadAll(request.Body)
					if state != "pending" || !strings.Contains(string(body), "remote-1") {
						t.Errorf("unexpected queue deletion in state %s: %s", state, body)
					}
					deleted.Store(true)
					state = "absent"
				case "/interrupt POST":
					if state != "running" {
						t.Errorf("unexpected interrupt in state %s", state)
					}
					interrupted.Store(true)
					state = "absent"
				default:
					http.NotFound(writer, request)
				}
			}))
			defer server.Close()
			client := &Client{HTTPClient: server.Client()}
			if err := client.Cancel(context.Background(), model.Node{BaseURL: server.URL}, "remote-1"); err != nil {
				t.Fatal(err)
			}
			if deleted.Load() != (initialState == "pending") || interrupted.Load() != (initialState == "running") {
				t.Fatalf("deleted=%v interrupted=%v", deleted.Load(), interrupted.Load())
			}
		})
	}
}
