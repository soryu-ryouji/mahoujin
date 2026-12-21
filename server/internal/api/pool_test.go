package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mahoujin/client/worker"
	"mahoujin/server/internal/model"
	"mahoujin/server/internal/provider"
	"mahoujin/server/internal/scheduler"
	"mahoujin/server/internal/store"
)

func TestPoolJobPinnedAcrossRestart(t *testing.T) {
	// Two accepted tasks must run concurrently, the third is constrained by SQL
	// and the scheduler. No agent, host or GPU registration participates.
	started := make(chan string, 4)
	release := make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer upstream-secret" {
			t.Error("missing pool credential")
		}
		switch {
		case r.URL.Path == "/health":
			w.WriteHeader(200)
		case r.URL.Path == "/files":
			if r.Header.Get("Content-Type") != "audio/wav" || !strings.HasSuffix(r.Header.Get("X-File-Name"), ".wav") {
				t.Error("audio metadata lost")
			}
			io.WriteString(w, `{"reference":"remote_wav"}`)
		case r.URL.Path == "/jobs" && r.Method == "POST":
			b, _ := io.ReadAll(r.Body)
			if !strings.Contains(string(b), `"model":"before"`) || !strings.Contains(string(b), `"audio":"remote_wav"`) {
				t.Errorf("not pinned or not uploaded: %s", b)
			}
			id := r.Header.Get("Idempotency-Key")
			started <- id
			fmt.Fprintf(w, `{"id":%q}`, id)
		case strings.HasPrefix(r.URL.Path, "/jobs/") && r.Method == "GET":
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
			io.WriteString(w, `{"status":"succeeded","artifacts":[{"id":"a1","mediaType":"audio/mpeg","name":"out.mp3"}]}`)
		case r.URL.Path == "/artifacts/a1":
			io.WriteString(w, "ID3")
		default:
			t.Errorf("unexpected path %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	dir := t.TempDir()
	t.Setenv("TEST_HTTP_JOB", "upstream-secret")
	p := `{"name":"tts","provider":"http-job","kind":"audio","config":{"model":"before"},"inputSchema":{"type":"object","required":["seconds","audio"],"properties":{"seconds":{"type":"integer","minimum":1,"maximum":10},"audio":{"type":"string"}},"additionalProperties":false},"outputs":[{"mediaType":"audio/mpeg"}]}`
	heartbeat := startWorker(t, worker.Resource{ID: "voice", Provider: "http-job", Capacity: 2, TokenEnv: "TEST_HTTP_JOB", BaseURL: upstream.URL, Enabled: true, Definitions: []model.PipelineInput{testDefinition(t, p)}, Kinds: []model.PipelineKind{"audio"}})
	var node model.Node
	open := func() (*store.Store, *scheduler.Scheduler, *API) {
		db, err := store.Open(filepath.Join(dir, "test.db"))
		if err != nil {
			t.Fatal(err)
		}
		jobs := scheduler.New(db, provider.NewRemoteRegistry("client-secret", db), dir, nil)
		app := New(db, jobs, "secret", "", nil)
		app.SetClientToken("client-secret")
		assertStatus(t, performRequest(app, "POST", "/api/v1/client/heartbeat", heartbeat, "client-secret"), 200)
		node, err = db.GetNode(t.Context(), store.NodeID("client-a", "voice"))
		if err != nil {
			t.Fatal(err)
		}
		return db, jobs, app
	}
	db, _, a := open()
	for _, route := range []string{"/api/v1/nodes", "/api/v1/providers"} {
		r := performRequest(a, "GET", route, "", "secret")
		if r.Code != 200 || strings.Contains(r.Body.String(), "upstream-secret") || !strings.Contains(r.Body.String(), "http-job") {
			t.Fatal("unsafe or missing catalog entry")
		}
	}

	for _, invalid := range []string{`{}`, `{"seconds":11,"audio":"x"}`, `{"seconds":1.5,"audio":"x"}`, `{"seconds":3,"audio":"x","typo":true}`} {
		assertStatus(t, performRequestWithKey(a, "POST", "/api/v1/jobs", `{"pipeline":"tts","input":`+invalid+"}", "secret", "invalid"), 400)
	}
	ids := []string{}
	for i := range 3 {
		r := performRequestWithKey(a, "POST", "/api/v1/jobs", `{"pipeline":"tts","input":{"seconds":3,"audio":"data:audio/wav;base64,UklGRg=="}}`, "secret", fmt.Sprint(i))
		assertStatus(t, r, 202)
		var j model.Job
		if err := json.Unmarshal(r.Body.Bytes(), &j); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, j.ID)
	}
	updated := startWorker(t, worker.Resource{ID: "voice", Provider: "http-job", Capacity: 2, BaseURL: upstream.URL, Enabled: true, Definitions: []model.PipelineInput{testDefinition(t, strings.Replace(p, "before", "after", 1))}})
	assertStatus(t, performRequest(a, "POST", "/api/v1/client/heartbeat", updated, "client-secret"), 200)
	// After restart the original Client republishes the matching revision.
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, jobs, a := open()
	defer db.Close()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- jobs.Run(ctx) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	for range 2 {
		select {
		case <-started:
		case <-time.After(4 * time.Second):
			t.Fatal("pool not parallel")
		}
	}
	select {
	case <-started:
		t.Fatal("capacity exceeded")
	case <-time.After(390 * time.Millisecond):
	}
	if ok, err := db.ClaimJob(ctx, ids[2], node, "tts", time.Now()); ok || err != nil {
		t.Fatalf("SQL oversubscribed: %v %v", ok, err)
	}
	close(release)
	for _, id := range ids {
		r := performRequest(a, "GET", "/api/v1/jobs/"+id+"?wait=4", "", "secret")
		var j model.Job
		if err := json.Unmarshal(r.Body.Bytes(), &j); err != nil || j.Status != model.JobSucceeded || len(j.Artifacts) != 1 || j.HostID != "" {
			t.Fatalf("job: %s", r.Body)
		}
		download := performRequest(a, "GET", j.Artifacts[0].URL, "", "secret")
		if download.Body.String() != "ID3" {
			t.Error("artifact mismatch")
		}
	}
}

func TestPoolUncertainSubmissionRequiresRelease(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			return
		}
		w.WriteHeader(503)
	}))
	defer upstream.Close()
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	heartbeat := startWorker(t, worker.Resource{ID: "studio", Provider: "http-job", Capacity: 1, BaseURL: upstream.URL, Enabled: true, Definitions: []model.PipelineInput{testDefinition(t, `{"name":"voice","provider":"http-job","kind":"audio","config":{"model":"tts"}}`)}})
	jobs := scheduler.New(db, provider.NewRemoteRegistry("client-secret", db), dir, nil)
	a := New(db, jobs, "secret", "", nil)
	a.SetClientToken("client-secret")
	assertStatus(t, performRequest(a, "POST", "/api/v1/client/heartbeat", heartbeat, "client-secret"), 200)
	node, err := db.GetNode(t.Context(), store.NodeID("client-a", "studio"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- jobs.Run(ctx) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	r := performRequestWithKey(a, "POST", "/api/v1/jobs", `{"pipeline":"voice","input":{},"maxAttempts":3}`, "secret", "pool")
	assertStatus(t, r, 202)
	var j model.Job
	if err := json.Unmarshal(r.Body.Bytes(), &j); err != nil {
		t.Fatal(err)
	}
	route := "/api/v1/jobs/" + j.ID
	r = performRequest(a, "GET", route+"?wait=4", "", "secret")
	if err := json.Unmarshal(r.Body.Bytes(), &j); err != nil || j.Status != model.JobFailed || !j.SlotHeld || j.Attempt != 1 {
		t.Fatal(r.Body)
	}
	assertStatus(t, performRequest(a, "POST", route+"/release-slot", "{}", "secret"), 400)
	assertStatus(t, performRequest(a, "POST", route+"/release-slot", `{"confirmed":true}`, ""), 401)
	assertStatus(t, performRequest(a, "POST", route+"/release-slot", `{"confirmed":true}`, "secret"), 204)
	n, err := db.GetNode(ctx, node.ID)
	if err != nil || n.InUse != 0 {
		t.Fatalf("slot was not released: %+v %v", n, err)
	}
}

// An installed third-party Client driver must require no Server registration.
// The public union for a provider is not the authority for routing a job.
func TestHeartbeatCapabilityScope(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	reg := provider.NewRemoteRegistry("client-secret", db)
	app := New(db, scheduler.New(db, reg, t.TempDir(), nil), "secret", "", nil)
	app.SetClientToken("client-secret")
	beat := func(id string, k model.PipelineKind, upload bool, enabled bool) {
		d := model.Capability{ID: "custom-driver", Label: "Custom", Target: "slots", Kinds: []model.PipelineKind{k}, FileUpload: upload}
		r := model.ClientResource{ID: "api", Provider: d.ID, Capability: d, Binding: strings.Repeat("a", 64), Capacity: 3, Enabled: enabled}
		input := model.PipelineInput{Name: "mix", Kind: k, Provider: d.ID, Config: []byte("{}"), Description: "mix"}
		pub, err := input.Publication()
		if err != nil {
			t.Fatal(err)
		}
		r.Publications = []model.Publication{pub}
		data, _ := json.Marshal(model.ClientHeartbeat{ClientID: id, HostID: id, WorkerURL: "http://localhost:9999", Resources: []model.ClientResource{r}})
		assertStatus(t, performRequest(app, "POST", "/api/v1/client/heartbeat", string(data), "client-secret"), 200)
	}
	beat("sound", "audio", false, true)
	beat("art", "image", true, true)
	items, err := reg.List(t.Context())
	if err != nil || len(items) != 1 || len(items[0].Kinds) != 2 || !items[0].FileUpload {
		t.Fatalf("union: %+v %v", items, err)
	}
	input := `{"pipeline":"mix","input":{"track":"data:audio/wav;base64,UklGRg=="}}`
	post := func(status int) {
		assertStatus(t, performRequestWithKey(app, "POST", "/api/v1/jobs", input, "secret", "cap"), status)
	}
	post(409)
	beat("sound", "audio", true, true)
	post(202)
	nodes, err := db.ListNodes(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	jobs, err := db.Queued(t.Context())
	if err != nil || len(jobs) != 1 || !jobs[0].NeedsUpload {
		t.Fatal(jobs, err)
	}
	beat("sound", "audio", false, true)
	for _, n := range nodes {
		if err = db.UpdateNodeHealth(t.Context(), n.ID, n.Provider, n.BaseURL, n.Binding, model.HealthOnline, "", time.Now()); err != nil {
			t.Fatal(err)
		}
		if ok, err := db.ClaimJob(t.Context(), jobs[0].ID, n, "mix", time.Now()); ok || err != nil {
			t.Fatalf("stale permission or wrong kind claimed by %s: %v", n.ClientID, err)
		}
	}
	beat("art", "image", true, false)
	beat("sound", "audio", false, false)
	if items, err = reg.List(t.Context()); err != nil || len(items) != 0 {
		t.Fatal(items, err)
	}
	post(200) // Replay stays available after withdrawal.
}
