package api

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mahoujin/client/worker"
	"mahoujin/server/internal/model"
)

func TestReplayAndRevisionAfterPipelineReplacement(t *testing.T) {
	p := `{"name":"demo","kind":"audio","provider":"comfyui","config":{"workflow":{"1":{"class_type":"Test","inputs":{"audio":"{{audio}}","text":"v1"}}}}}`
	a := newAgentAPI(t, false, http.NotFound, testDefinition(t, p))
	pipeline, err := a.store.GetPipeline(t.Context(), "demo")
	if err != nil {
		t.Fatal(err)
	}
	body := `{"pipeline":"demo","pipelineRevision":"` + pipeline.Revision + `","input":{"audio":"data:audio/wav;base64,UklGRg=="}}`
	post := func(b, key string, status int) model.Job {
		r := performRequestWithKey(a, "POST", "/api/v1/jobs", b, "secret", key)
		assertStatus(t, r, status)
		var job model.Job
		if status >= 400 {
			return job
		}
		if err := json.Unmarshal(r.Body.Bytes(), &job); err != nil {
			t.Fatal(err)
		}
		return job
	}
	first := post(body, "inline", 202)
	updated := startWorker(t, worker.Resource{ID: "comfyui", Provider: "comfyui", BaseURL: "http://localhost:8188", Enabled: true, Definitions: []model.PipelineInput{testDefinition(t, strings.Replace(p, "v1", "v2", 1))}})
	assertStatus(t, performRequest(a, "POST", "/api/v1/client/heartbeat", updated, "client-secret"), 200)
	if replay := post(body, "inline", 200); replay.ID != first.ID || string(replay.Input) != string(first.Input) {
		t.Fatal("not a replay")
	}
	post(strings.Replace(body, "UklGRg==", "AQID", 1), "inline", 409)
	post(body, "new", 409)
	history := performRequest(a, "GET", "/api/v1/jobs/"+first.ID+"/pipeline", "", "secret")
	assertStatus(t, history, 200)
	if !strings.Contains(history.Body.String(), "v1") {
		t.Fatal("job pipeline mutated")
	}
	old, err := a.store.GetRevision(t.Context(), first.PipelineRevision)
	if err != nil || !strings.Contains(string(old.Config), "v1") {
		t.Fatalf("snapshot %s: %v", old.Config, err)
	}
}

func TestConcurrentInlineReplayCreatesOneFile(t *testing.T) {
	const pipeline = `{"name":"ref","kind":"image","provider":"comfyui","config":{"workflow":{"1":{"inputs":{"image":"{{image}}"}}}}}`
	a := newAgentAPI(t, false, http.NotFound, testDefinition(t, pipeline))
	const body = `{"pipeline":"ref","input":{"image":"data:image/png;base64,AA=="}}`
	results := make(chan int, 12)
	for range 12 {
		go func() { results <- performRequestWithKey(a, "POST", "/api/v1/jobs", body, "secret", "same").Code }()
	}
	created := 0
	for range 12 {
		switch code := <-results; code {
		case 202:
			created++
		case 200:
		default:
			t.Errorf("unexpected replay status %d", code)
		}
	}
	entries, err := os.ReadDir(filepath.Join(a.dataDir(), "job-files"))
	if err != nil || len(entries) != 2 || created != 1 {
		t.Fatalf("expected one file plus metadata: created=%d entries=%d err=%v", created, len(entries), err)
	}
}
