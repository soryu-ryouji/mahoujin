package store

import (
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
	p := model.Pipeline{Name: "voice", Provider: "http-job", Kind: "audio", Config: []byte(`{"model":"tts"}`)}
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
}
