package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mahoujin/server/internal/jobfiles"
	"mahoujin/server/internal/model"
)

func TestJobAndArtifactPermissions(t *testing.T) {
	app, db, legacy := newWaitTestAPI(t)
	ctx := t.Context()
	const admin = "secret"
	alice, first, err := db.CreateUser(ctx, "Alice", "user", nil)
	if err != nil {
		t.Fatal(err)
	}
	_, second, err := db.CreateUser(ctx, "Bob", "user", nil)
	if err != nil {
		t.Fatal(err)
	}
	agent, err := db.IssueToken(ctx, alice.ID, "Agent", false)
	if err != nil {
		t.Fatal(err)
	}

	call := func(token, method, path, body string, status int) string {
		t.Helper()
		w := performRequest(app, method, "/api/v1"+path, body, token)
		assertStatus(t, w, status)
		return w.Body.String()
	}
	submit := func(token, key, body string, status int) model.Job {
		t.Helper()
		w := performRequestWithKey(app, "POST", "/api/v1/jobs", body, token, key)
		assertStatus(t, w, status)
		var j model.Job
		if status < 300 {
			if err := json.Unmarshal(w.Body.Bytes(), &j); err != nil {
				t.Fatal(err)
			}
		}
		return j
	}
	const body = `{"pipeline":"image","input":{"prompt":"private prompt","ref":"data:image/png;base64,cG5n"}}`
	a := submit(first, "same-key", body, 202)
	if a.OwnerID != alice.ID || a.ID == "" || submit(agent, "same-key", body, 200).ID != a.ID {
		t.Fatal("agent and Web did not share the same user history")
	}
	b := submit(second, "same-key", body, 202)
	if a.ID == b.ID || a.OwnerID == b.OwnerID {
		t.Fatal("cross-user idempotency collision")
	}
	submit(second, "same-key", `{"pipeline":"image","input":{}}`, 409)
	submit(second, "forged", `{"pipeline":"image","ownerId":"admin","input":{}}`, 400)
	var inline struct{ Ref string }
	if err := json.Unmarshal(a.Input, &inline); err != nil || !strings.HasPrefix(inline.Ref, "file:") {
		t.Fatal("missing inline file")
	}
	var upload jobFileResponse
	if err := json.Unmarshal([]byte(call(first, "POST", "/files", "png", 201)), &upload); err != nil {
		t.Fatal(err)
	}
	if _, err := jobfiles.Save(app.dataDir(), "old_file", "ref.png", "image/png", []byte("png")); err != nil {
		t.Fatal(err)
	}
	for i, ref := range []string{inline.Ref, upload.Reference, "file:old_file"} {
		request := fmt.Sprintf(`{"pipeline":"image","input":{"refs":[{"file":%q}]}}`, ref)
		key := fmt.Sprint("ref-", i)
		submit(second, key, request, 400)
		if i == 2 {
			submit(first, key, request, 400)
			submit(admin, key, request, 202)
		} else {
			submit(admin, key, request, 400)
			submit(agent, key, request, 202)
		}
	}
	for _, path := range []string{"/clients", "/nodes", "/nodes/node/monitor", "/catalog", "/users"} {
		call(first, "GET", path, "", 403)
	}
	for _, path := range []string{"/deployments", "/jobs/prune", "/jobs/" + a.ID + "/release-slot", "/hosts/host/unblock", "/nodes/node/check"} {
		call(first, "POST", path, "{}", 403)
	}
	for _, path := range []string{"/summary", "/pipelines", "/me"} {
		call(first, "GET", path, "", 200)
	}
	for _, tail := range []string{"", "?wait=1", "/pipeline"} {
		call(second, "GET", "/jobs/"+a.ID+tail, "", 404)
		call(admin, "GET", "/jobs/"+a.ID+tail, "", 200)
	}
	call(second, "POST", "/jobs/"+a.ID+"/cancel", "", 404)
	call(second, "DELETE", "/jobs/"+a.ID, "", 404)
	call(first, "GET", "/jobs/"+legacy.ID, "", 404)
	call(admin, "GET", "/jobs/"+legacy.ID, "", 200)
	call(agent, "GET", "/jobs/"+a.ID+"/pipeline", "", 200)
	for _, job := range []model.Job{a, b} {
		if err := db.FinishJob(ctx, job.ID, model.JobSucceeded, "private failure"); err != nil {
			t.Fatal(err)
		}
		dir := filepath.Join(app.dataDir(), "jobs", job.ID)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		artifact := model.Artifact{ID: "art_" + job.ID, JobID: job.ID, Name: "private.png", MediaType: "image/png", Size: 3, CreatedAt: time.Now()}
		path := filepath.Join(dir, artifact.ID+".png")
		if err := os.WriteFile(path, []byte("png"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := db.CreateArtifact(ctx, artifact, path); err != nil {
			t.Fatal(err)
		}
	}
	url := "/artifacts/art_" + a.ID + "/content"
	if got := call(agent, "GET", url, "", 200); got != "png" {
		t.Fatal("missing image")
	}
	call(second, "GET", url, "", 404)
	call(second, http.MethodHead, url, "", 404)
	if got := call(admin, "GET", url, "", 200); got != "png" {
		t.Fatal("administrator cannot download another user's artifact")
	}
	call(admin, http.MethodHead, url, "", 200)
	for _, path := range []string{"/jobs", "/jobs?status=succeeded&limit=1"} {
		list := call(first, "GET", path, "", 200)
		if strings.Contains(list, b.ID) || strings.Contains(list, legacy.ID) || !strings.Contains(list, a.ID) {
			t.Fatal("user list was not filtered before limit")
		}
	}
	list := call(admin, "GET", "/jobs?status=succeeded", "", 200)
	if !strings.Contains(list, "Alice") || !strings.Contains(list, a.ID) {
		t.Fatal("missing monitored job")
	}
	for _, visible := range []string{"private prompt", "same-key", "private.png", "art_" + a.ID, "private failure", inline.Ref} {
		if !strings.Contains(list, visible) {
			t.Fatalf("administrator list omitted %s", visible)
		}
	}
	if strings.Contains(call(admin, "GET", "/jobs?mine=true", "", 200), a.ID) {
		t.Fatal("mine filter ignored")
	}
	call(first, "POST", "/artifacts/batch-delete", fmt.Sprintf(`{"ids":["art_%s","art_%s"]}`, a.ID, b.ID), 404)
	call(first, "POST", "/jobs/batch-delete", fmt.Sprintf(`{"ids":["%s","%s"]}`, a.ID, b.ID), 404)
	call(first, "GET", url, "", 200)
	call(first, "POST", "/artifacts/batch-delete", fmt.Sprintf(`{"ids":["art_%s"]}`, a.ID), 200)
	call(agent, "GET", url, "", 404)
	call(first, "DELETE", "/jobs/"+a.ID, "", 204)
	call(second, "GET", "/artifacts/art_"+b.ID+"/content", "", 200)
	call(admin, "DELETE", "/jobs/"+b.ID, "", 204)
	call(second, "GET", "/artifacts/art_"+b.ID+"/content", "", 404)
	cancelled := submit(second, "admin-cancel", body, 202)
	if got := call(admin, "POST", "/jobs/"+cancelled.ID+"/cancel", "", 200); !strings.Contains(got, `"status":"cancelled"`) {
		t.Fatalf("administrator could not cancel another user's job: %s", got)
	}
}
