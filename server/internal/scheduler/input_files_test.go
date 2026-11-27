package scheduler

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"

	"mahoujin/server/internal/jobfiles"
	"mahoujin/server/internal/model"
	"mahoujin/server/internal/provider"
)

type recordingUploader struct {
	provider.Provider
	names  []string
	bodies []string
}

func (u *recordingUploader) UploadFile(_ context.Context, _ model.Node, name, _ string, data io.Reader) (string, error) {
	content, _ := io.ReadAll(data)
	u.names = append(u.names, name)
	u.bodies = append(u.bodies, string(content))
	return "remote-" + name, nil
}

func TestPrepareInputUploadsReferencedFiles(t *testing.T) {
	directory := t.TempDir()
	file, err := jobfiles.Save(directory, "file_reference01", "ref.png", "image/png", []byte("png-content"))
	if err != nil {
		t.Fatal(err)
	}
	sched := &Scheduler{dataDir: directory}
	uploader := &recordingUploader{}
	input := []byte(`{"image":"file:` + file.ID + `","seed":9007199254740993}`)

	prepared, err := sched.prepareInput(context.Background(), uploader, model.Node{ID: "node"}, input, "job-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(uploader.names) != 1 || uploader.names[0] != "mj_job-1_1.png" || uploader.bodies[0] != "png-content" {
		t.Fatalf("uploads = %+v / %+v", uploader.names, uploader.bodies)
	}
	var decoded map[string]any
	if err := json.Unmarshal(prepared, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded["image"] != "remote-mj_job-1_1.png" {
		t.Fatalf("image = %v", decoded["image"])
	}
	if !strings.Contains(string(prepared), "9007199254740993") {
		t.Fatalf("seed lost precision: %s", prepared)
	}
}

func TestPrepareInputLeavesPlainInputUntouched(t *testing.T) {
	sched := &Scheduler{dataDir: t.TempDir()}
	input := []byte(`{"image":"已有图片.png"}`)
	prepared, err := sched.prepareInput(context.Background(), &recordingUploader{}, model.Node{}, input, "job-1")
	if err != nil {
		t.Fatal(err)
	}
	if string(prepared) != string(input) {
		t.Fatalf("input changed: %s", prepared)
	}
}

func TestPrepareInputRejectsMissingFile(t *testing.T) {
	sched := &Scheduler{dataDir: t.TempDir()}
	_, err := sched.prepareInput(context.Background(), &recordingUploader{}, model.Node{}, []byte(`{"image":"file:file_missing01"}`), "job-1")
	if err == nil || !provider.IsSafe(err) {
		t.Fatalf("expected safe error, got %v", err)
	}
}
