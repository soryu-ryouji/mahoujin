package store

import (
	"database/sql"
	"path/filepath"
	"testing"

	"mahoujin/server/internal/model"
)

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
