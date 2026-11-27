package comfyui

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"mahoujin/server/internal/model"
	baseprovider "mahoujin/server/internal/provider"
)

func TestHistoryRetriesOnlyTransientErrors(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		requests.Add(1)
		http.Error(writer, "temporarily unavailable", http.StatusServiceUnavailable)
	}))
	defer server.Close()
	client := &Client{HTTPClient: server.Client(), PollInterval: time.Millisecond}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, err := client.Wait(ctx, model.Node{BaseURL: server.URL}, "remote")
	if err == nil || requests.Load() != 5 {
		t.Fatalf("expected five failed history reads, requests=%d err=%v", requests.Load(), err)
	}
}

func TestHistoryRejectsMalformedJSONImmediately(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		requests.Add(1)
		writer.Write([]byte(`not-json`))
	}))
	defer server.Close()
	client := &Client{HTTPClient: server.Client(), PollInterval: time.Millisecond}
	_, err := client.Wait(context.Background(), model.Node{BaseURL: server.URL}, "remote")
	if err == nil || requests.Load() != 1 {
		t.Fatalf("expected immediate decode failure, requests=%d err=%v", requests.Load(), err)
	}
}

func TestHistoryDetectsEvictedJob(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/history/remote":
			writer.Write([]byte(`{}`))
		case "/queue":
			writer.Write([]byte(`{"queue_running":[],"queue_pending":[]}`))
		default:
			http.NotFound(writer, request)
		}
	}))
	defer server.Close()
	client := &Client{HTTPClient: server.Client(), PollInterval: time.Millisecond}
	_, err := client.Wait(context.Background(), model.Node{BaseURL: server.URL}, "remote")
	if err == nil || !baseprovider.IsRemoteStatus(err) {
		t.Fatalf("expected terminal evicted-job result, got %v", err)
	}
}

func TestHistoryCollects3DArtifacts(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/history/remote" {
			http.NotFound(writer, request)
			return
		}
		writer.Write([]byte(`{
			"remote": {
				"status": {"status_str": "success", "completed": true},
				"outputs": {
					"9": {"3d": [{"filename": "ComfyUI_00001_.glb", "subfolder": "3d", "type": "output"}]},
					"12": {"images": [{"filename": "preview.png", "subfolder": "3d", "type": "output"}]}
				}
			}
		}`))
	}))
	defer server.Close()
	client := &Client{HTTPClient: server.Client(), PollInterval: time.Millisecond}
	artifacts, err := client.Wait(context.Background(), model.Node{BaseURL: server.URL}, "remote")
	if err != nil {
		t.Fatalf("wait: %v", err)
	}
	if len(artifacts) != 2 {
		t.Fatalf("expected two artifacts, got %d: %+v", len(artifacts), artifacts)
	}
	mediaTypes := map[string]string{}
	for _, artifact := range artifacts {
		mediaTypes[artifact.Name] = artifact.MediaType
	}
	if mediaTypes["ComfyUI_00001_.glb"] != "model/gltf-binary" {
		t.Fatalf("glb media type = %q", mediaTypes["ComfyUI_00001_.glb"])
	}
	if mediaTypes["preview.png"] != "image/png" {
		t.Fatalf("png media type = %q", mediaTypes["preview.png"])
	}
}
