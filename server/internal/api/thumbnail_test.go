package api

import (
	"bytes"
	"image"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"mahoujin/server/internal/model"
)

func TestPrivateArtifactThumbnails(t *testing.T) {
	app, db, job := newWaitTestAPI(t)
	ctx := t.Context()
	owner, token, err := db.CreateUser(ctx, "artist", "user", nil)
	if err != nil {
		t.Fatal(err)
	}
	_, other, err := db.CreateUser(ctx, "other", "user", nil)
	if err != nil {
		t.Fatal(err)
	}
	job.ID, job.IdempotencyKey, job.OwnerID = "private-job", "private-job", owner.ID
	if _, _, err := db.CreateJob(ctx, job); err != nil {
		t.Fatal(err)
	}
	if err := db.FinishJob(ctx, job.ID, model.JobSucceeded, ""); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(app.dataDir(), "jobs", job.ID)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	var src bytes.Buffer
	if err := png.Encode(&src, image.NewGray(image.Rect(0, 0, 1024, 512))); err != nil {
		t.Fatal(err)
	}
	add := func(id, kind string, data []byte) {
		t.Helper()
		path := filepath.Join(dir, id+".png")
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		file := model.Artifact{ID: id, JobID: job.ID, Name: "original.png", MediaType: kind, Size: int64(len(data)), CreatedAt: time.Now()}
		if err := db.CreateArtifact(ctx, file, path); err != nil {
			t.Fatal(err)
		}
	}
	add("private", "image/png", src.Bytes())
	const path = "/api/v1/artifacts/private/content"
	for _, size := range []int{128, 480, 128} {
		url := path + "?size=" + strconv.Itoa(size)
		r := performRequest(app, http.MethodGet, url, "", token)
		assertStatus(t, r, 200)
		if r.Header().Get("Cache-Control") != "no-store" || r.Header().Get("Content-Type") != "image/jpeg" {
			t.Fatalf("unexpected headers %v", r.Header())
		}
		img, _, err := image.Decode(r.Body)
		if err != nil || img.Bounds() != image.Rect(0, 0, size, size/2) {
			t.Fatalf("invalid %dpx thumbnail: %v", size, err)
		}
		assertStatus(t, performRequest(app, http.MethodGet, url, "", ""), 401)
		assertStatus(t, performRequest(app, http.MethodGet, url, "", other), 404)
		assertStatus(t, performRequest(app, http.MethodGet, url, "", "secret"), 404)
	}
	for _, query := range []string{"size=", "size=full", "size=4096", "size=128&size=480"} {
		assertStatus(t, performRequest(app, http.MethodGet, path+"?"+query, "", token), 400)
	}
	r := performRequest(app, http.MethodGet, path, "", token)
	assertStatus(t, r, 200)
	if !bytes.Equal(r.Body.Bytes(), src.Bytes()) || r.Header().Get("Content-Disposition") == "" {
		t.Fatal("preview changed the original download")
	}
	if _, err := app.scheduler.DeleteArtifacts(ctx, []string{"private"}); err != nil {
		t.Fatal(err)
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
		t.Fatalf("private files left after deletion: %v %v", files, err)
	}
	assertStatus(t, performRequest(app, http.MethodGet, path+"?size=128", "", token), 404)
	add("broken", "image/png", []byte("broken"))
	add("audio", "audio/wav", []byte("audio"))
	for _, id := range []string{"broken", "audio"} {
		url := "/api/v1/artifacts/" + id + "/content"
		assertStatus(t, performRequest(app, http.MethodGet, url+"?size=128", "", token), 415)
		assertStatus(t, performRequest(app, http.MethodGet, url, "", token), 200)
	}
}
