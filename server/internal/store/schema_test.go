package store

import (
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"mahoujin/server/internal/model"
)

func TestMigrateLegacyJobsPreservesQueueAndArtifacts(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = raw.Exec(`
CREATE TABLE pipeline_revisions(revision TEXT PRIMARY KEY,snapshot TEXT NOT NULL);
INSERT INTO pipeline_revisions VALUES('rev','{}');
CREATE TABLE jobs (
 pipeline_revision TEXT NOT NULL REFERENCES pipeline_revisions(revision),request_hash TEXT,slot_held INTEGER,
 id TEXT PRIMARY KEY,idempotency_key TEXT NOT NULL UNIQUE,pipeline_name TEXT,kind TEXT,provider TEXT,
 input_json TEXT,needs_upload INTEGER,status TEXT,attempt INTEGER,max_attempts INTEGER,node_id TEXT,
 host_id TEXT,remote_job_id TEXT,error TEXT,created_at TEXT,updated_at TEXT,started_at TEXT,finished_at TEXT
);
INSERT INTO jobs VALUES
 ('rev','hash',0,'first','same','p','image','comfyui','{}',1,'queued',0,1,'','','','','2026-01-01T00:00:00Z','2026-01-01T00:00:00Z',NULL,NULL),
 ('rev','hash',0,'another','prev','p','image','comfyui','{}',0,'queued',0,1,'','','','','2026-01-01T00:00:00Z','2026-01-01T00:00:00Z',NULL,NULL),
 ('rev','hash',0,'done','last','p','image','comfyui','{}',0,'succeeded',1,1,'n','h','r','','2026-01-01T00:00:00Z','2026-01-01T00:00:00Z',NULL,NULL);
CREATE TABLE artifacts(id TEXT PRIMARY KEY,job_id TEXT NOT NULL REFERENCES jobs(id) ON DELETE CASCADE,
 name TEXT,media_type TEXT,size INTEGER,storage_path TEXT,created_at TEXT);
INSERT INTO artifacts VALUES ('pic','done','p.png','image/png',3,'path','2026-01-01T00:00:00Z');
`)
	if err != nil {
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	queue, err := s.Queued(ctx)
	if err != nil || len(queue) != 2 || queue[0].ID != "first" || queue[1].ID != "another" || !queue[0].NeedsUpload {
		t.Fatalf("queue changed: %v %v", queue, err)
	}
	j, err := s.GetJobByIdempotencyKey(ctx, "", "last")
	if err != nil || j.OwnerID != "" || len(j.Artifacts) != 1 || j.Artifacts[0].ID != "pic" || j.RemoteJobID != "r" {
		t.Fatalf("legacy job lost: %+v %v", j, err)
	}
	p := model.Pipeline{Name: "p", Kind: "image", Provider: "comfyui", Config: []byte("{}")}
	now := time.Now()
	if _, created, err := s.Enqueue(ctx, model.Job{OwnerID: AdminID, ID: "new", IdempotencyKey: "same", Pipeline: p.Name, Kind: p.Kind, Provider: p.Provider, Input: []byte("{}"), Status: "queued", CreatedAt: now, UpdatedAt: now}, p); err != nil || !created {
		t.Fatalf("old unique constraint retained: %v", err)
	}
	if err := s.DeleteJobs(ctx, []string{"done"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetArtifact(ctx, "pic"); !errors.Is(err, ErrNotFound) {
		t.Fatal("artifact cascade missing", err)
	}
}

func TestOpenPreservesPipelinesOnRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mahoujin.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	p := model.Pipeline{Name: "voice", Alias: "语音合成", Provider: "http-job", Kind: "audio", Config: []byte(`{"model":"tts"}`)}
	if err := db.CreatePipeline(t.Context(), p); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	got, err := reopened.GetPipeline(t.Context(), p.Name)
	if err != nil {
		t.Fatal(err)
	}
	if got.Digest() != p.Digest() {
		t.Fatalf("pipeline changed after restart: %+v", got)
	}
	if got.Alias != p.Alias {
		t.Fatalf("pipeline alias changed after restart: %+v", got)
	}
}

func TestOpenAddsAliasColumnToExistingDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`CREATE TABLE pipelines (
		name TEXT PRIMARY KEY,
		kind TEXT NOT NULL,
		provider TEXT NOT NULL,
		description TEXT NOT NULL DEFAULT '',
		config_json TEXT NOT NULL,
		input_schema TEXT NOT NULL DEFAULT 'null',
		outputs_json TEXT NOT NULL DEFAULT 'null',
		created_at TEXT NOT NULL,
		updated_at TEXT NOT NULL
	)`); err != nil {
		raw.Close()
		t.Fatal(err)
	}
	if _, err := raw.Exec(`INSERT INTO pipelines
		(name,kind,provider,description,config_json,input_schema,outputs_json,created_at,updated_at)
		VALUES('voice','audio','http-job','既有说明','{}','null','null','2026-01-01T00:00:00Z','2026-01-01T00:00:00Z')`); err != nil {
		raw.Close()
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	p, err := db.GetPipeline(t.Context(), "voice")
	if err != nil {
		t.Fatal(err)
	}
	if p.Alias != "" || p.Description != "既有说明" {
		t.Fatalf("migration changed existing pipeline: %+v", p)
	}
}
