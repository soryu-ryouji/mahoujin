package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"mahoujin/client/worker"
	"mahoujin/server/internal/model"
	"mahoujin/server/internal/provider"
	"mahoujin/server/internal/scheduler"
	"mahoujin/server/internal/store"
)

func TestPublishedPipelineLifecycle(t *testing.T) {
	ctx := t.Context()
	db, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	app := New(db, scheduler.New(db, provider.NewRemoteRegistry("worker", db), t.TempDir(), nil), "admin", "", nil)
	app.SetClientToken("worker")
	beat := func(client string, p model.PipelineInput, compact bool, status int) string {
		t.Helper()
		h := model.ClientHeartbeat{ClientID: client, HostID: client, WorkerURL: "http://localhost:9100"}
		if p.Name != "" {
			w, err := worker.New(client, client, "worker", []worker.Resource{{ID: "studio", Name: client + " studio", Provider: "http-job",
				Enabled: true, BaseURL: "http://localhost:8080", Definitions: []model.PipelineInput{p}}})
			if err != nil {
				t.Fatal(err)
			}
			h.Resources = w.Resources()
			if compact {
				h.Resources[0].Publications[0].Definition = nil
			}
		}
		if status == 409 {
			if _, _, err := db.ApplyHeartbeat(ctx, &h, time.Now()); !errors.Is(err, store.ErrDefinitionRequired) {
				t.Fatal(err)
			}
			return ""
		}
		return strings.Join(seedRoutes(t, db, h), ",")
	}
	get := func(name string) model.Pipeline {
		t.Helper()
		p, err := db.GetPipeline(ctx, name)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	supports := func(client, name string) bool {
		t.Helper()
		node, err := db.GetNode(ctx, store.NodeID(client, "studio"))
		if err != nil {
			t.Fatal(err)
		}
		return slices.Contains(node.Pipelines, name)
	}
	p := model.PipelineInput{Name: "voice", Alias: "语音合成", Provider: "http-job", Kind: "audio", Description: "提供 text，返回 MP3",
		Config:      json.RawMessage(`{"model":"private-model","parameters":{"speed":1}}`),
		InputSchema: &model.InputSchema{Type: "object", Required: []string{"text"}}, Outputs: []model.Output{{MediaType: "audio/mpeg"}}}
	beat("a", p, false, 200)
	original := get("voice")
	beat("a", p, true, 200)
	beat("b", p, true, 409)
	p.Config = json.RawMessage(`{ "parameters": {"speed":1}, "model":"private-model" }`)
	beat("b", p, false, 200)
	if !supports("a", "voice") || !supports("b", "voice") || !original.UpdatedAt.Equal(get("voice").UpdatedAt) {
		t.Fatal("identical content did not share the original")
	}
	for _, method := range []string{"PUT", "DELETE"} {
		assertStatus(t, performRequest(app, method, "/api/v1/pipelines/voice", "{}", "admin"), 404)
	}
	assertStatus(t, performRequest(app, "POST", "/api/v1/pipelines", "{}", "admin"), 405)
	assertStatus(t, performRequest(app, "POST", "/api/v1/nodes/"+store.NodeID("a", "studio")+"/workflows", "{}", "admin"), 404)
	n, err := db.GetNode(ctx, store.NodeID("a", "studio"))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.UpdateNodeHealth(ctx, n.ID, p.Provider, n.BaseURL, n.Binding, model.HealthOnline, "ok", time.Now()); err != nil {
		t.Fatal(err)
	}
	catalog := func() string {
		r := performRequest(app, http.MethodGet, "/api/v1/pipelines", "", "admin")
		assertStatus(t, r, 200)
		return r.Body.String()
	}
	body := catalog()
	for _, want := range []string{p.Alias, p.Description, "inputSchema", "audio/mpeg", original.Revision, `"onlineResources":1`} {
		if !strings.Contains(body, want) {
			t.Fatal(body)
		}
	}
	if strings.Contains(body, "private-model") || strings.Contains(body, "config") {
		t.Fatal("agent got private config")
	}
	job := performRequestWithKey(app, "POST", "/api/v1/jobs", `{"pipeline":"voice","input":{"text":"hello"}}`, "admin", "key1")
	assertStatus(t, job, 202)
	var queued model.Job
	if err := json.Unmarshal(job.Body.Bytes(), &queued); err != nil {
		t.Fatal(err)
	}

	// An expired Client must not get work between heartbeat expiry and cleanup,
	// even if its last provider check is still marked healthy.
	future := time.Now().Add(model.HeartbeatTimeout + time.Second)
	if ok, err := db.ClaimJob(ctx, queued.ID, n, p.Name, future); err != nil || ok {
		t.Fatal("claimed on expired Client", err)
	}
	freshness, err := db.ListPipelines(ctx, future.Add(-model.HeartbeatTimeout))
	if err != nil || len(freshness) != 1 || freshness[0].OnlineResources != 0 {
		t.Fatal(freshness, err)
	}

	// A description-only disagreement is still a publication conflict.
	diff := p
	diff.Description = "另一个说明"
	if !strings.Contains(beat("b", diff, false, 200), "冲突") || supports("b", "voice") || get("voice").Description != p.Description {
		t.Fatal("usage conflict")
	}
	nodes := func() string {
		return performRequest(app, "GET", "/api/v1/nodes", "", "admin").Body.String()
	}
	if !strings.Contains(nodes(), `"publicationConflicts":["voice"]`) {
		t.Fatal("no conflict warning on the node")
	}
	diff.Config = json.RawMessage(`{"model":"other"}`)
	if !strings.Contains(beat("b", diff, false, 200), "冲突") || supports("b", "voice") {
		t.Fatal("config conflict")
	}
	beat("b", p, false, 200)
	if strings.Contains(nodes(), "publicationConflicts") {
		t.Fatal("conflict remained after resolution")
	}
	if _, err = db.RemoveStaleClientNodes(ctx, time.Now().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if offline := catalog(); !strings.Contains(offline, `"onlineResources":0`) || strings.Count(offline, `"status":"client_offline"`) != 2 || get("voice").Revision != original.Revision {
		t.Fatal("offline deleted pipeline")
	}
	renamed := p
	renamed.Name = "spoken"
	beat("a", renamed, false, 200)
	if get("voice").Revision != original.Revision || !supports("a", "spoken") {
		t.Fatal("lost other publisher")
	}
	beat("b", renamed, false, 200)
	if _, err = db.GetPipeline(ctx, "voice"); !errors.Is(err, store.ErrNotFound) {
		t.Fatal("old name still present")
	}
	snap := performRequest(app, "GET", "/api/v1/jobs/"+queued.ID+"/pipeline", "", "admin")
	assertStatus(t, snap, 200)
	if !strings.Contains(snap.Body.String(), original.Revision) {
		t.Fatal("snapshot lost")
	}
	beat("b", model.PipelineInput{}, false, 200)
	before := get("spoken").Revision
	display := renamed
	display.Name = "spoken"
	display.Alias = "语音合成 Pro"
	display.Description = "另一个说明"
	beat("a", display, false, 200)
	if get("spoken").Alias != display.Alias || get("spoken").Description != display.Description || !supports("a", "spoken") {
		t.Fatal("sole publisher cannot update")
	}
	if get("spoken").Revision != before {
		t.Fatal("alias and description changed the execution revision")
	}
	beat("a", model.PipelineInput{}, false, 200)
	if _, err = db.GetPipeline(ctx, "spoken"); !errors.Is(err, store.ErrNotFound) {
		t.Fatal("last withdrawal did not remove definition")
	}
}
