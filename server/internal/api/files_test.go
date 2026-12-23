package api

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mahoujin/client/provider/comfyui"
	"mahoujin/server/internal/jobfiles"
	"mahoujin/server/internal/model"
	"mahoujin/server/internal/provider"
	"mahoujin/server/internal/scheduler"
	"mahoujin/server/internal/store"
)

func newFileAPI(t *testing.T) (*API, string) {
	t.Helper()
	directory := t.TempDir()
	return &API{scheduler: scheduler.New(nil, nil, directory, slog.New(slog.DiscardHandler))}, directory
}

func TestLoaderInputsUseOwnedReferences(t *testing.T) {
	p := model.Pipeline{Provider: model.ProviderComfyUI, Config: []byte(`{"workflow":{
		"1":{"class_type":"LoadImage","inputs":{"image":"{{ photo }}"}},
		"2":{"class_type":"LoadAudio","inputs":{"audio":"{{ref_audio}}"}},
		"3":{"class_type":"LoadImage","inputs":{"image":"shared/default.png"}}
	}}`)}
	valid := map[string]any{"photo": "data:image/png;base64,AA==", "ref_audio": "file:file_input"}
	if err := validateLoaderInputs(p, valid); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"photo", "ref_audio"} {
		value := valid[key]
		valid[key] = "other-user.png"
		if err := validateLoaderInputs(p, valid); err == nil {
			t.Fatal("accepted a raw worker filename")
		}
		valid[key] = value
	}
}

func TestUploadFileEndpointStoresFile(t *testing.T) {
	api, directory := newFileAPI(t)
	request := httptest.NewRequest(http.MethodPost, "/api/v1/files", strings.NewReader("png-data"))
	request.Header.Set("Content-Type", "image/png")
	request.Header.Set("X-File-Name", "reference.png")
	recorder := httptest.NewRecorder()
	api.handleUploadFile(recorder, request)

	if recorder.Code != http.StatusCreated {
		t.Fatalf("status = %d body = %s", recorder.Code, recorder.Body.String())
	}
	var response jobFileResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.Reference != "file:"+response.ID || response.MediaType != "image/png" || response.Size != int64(len("png-data")) {
		t.Fatalf("response = %+v", response)
	}
	file, data, err := jobfiles.Open(directory, response.ID)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "png-data" || file.Name != "reference.png" {
		t.Fatalf("stored = %+v data=%q", file, data)
	}
}

func TestCaptureInputFilesConvertsDataURL(t *testing.T) {
	api, directory := newFileAPI(t)
	payload := base64.StdEncoding.EncodeToString([]byte("jpeg-bytes"))
	input := map[string]any{"image": "data:image/jpeg;base64," + payload, "title": "axe"}

	captured, err := api.captureInputFiles(input, store.User{ID: "alice"})
	if err != nil {
		t.Fatal(err)
	}
	object := captured.(map[string]any)
	reference, _ := object["image"].(string)
	if !strings.HasPrefix(reference, "file:") {
		t.Fatalf("image = %q", object["image"])
	}
	id := strings.TrimPrefix(reference, "file:")
	file, data, err := jobfiles.Open(directory, id)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "jpeg-bytes" || file.MediaType != "image/jpeg" || file.OwnerID != "alice" {
		t.Fatalf("stored = %+v data=%q", file, data)
	}
	if object["title"] != "axe" {
		t.Fatalf("title changed: %v", object["title"])
	}
}

func TestCaptureInputFilesRejectsUnknownReference(t *testing.T) {
	api, _ := newFileAPI(t)
	_, err := api.captureInputFiles(map[string]any{"image": "file:file_missing01"}, store.User{ID: "alice"})
	if err == nil || !strings.Contains(err.Error(), "不存在") {
		t.Fatalf("expected missing-file error, got %v", err)
	}
}

func TestCreateJobAcceptsInlineImage(t *testing.T) {
	directory := t.TempDir()
	storage, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer storage.Close()
	now := time.Now()
	if err := storage.CreatePipeline(t.Context(), model.Pipeline{
		Name: "comfyui-text2img", Kind: model.PipelineKindImage, Provider: model.ProviderComfyUI,
		Config:    json.RawMessage(`{"workflow":{"1":{"class_type":"Test","inputs":{}}}}`),
		CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	providers := provider.NewRegistry(comfyui.Definition(comfyui.NewClient()))
	application := New(storage, scheduler.New(storage, providers, directory, slog.New(slog.DiscardHandler)),
		"secret", "", slog.New(slog.DiscardHandler))

	payload := base64.StdEncoding.EncodeToString([]byte("png-reference"))
	body := `{"pipeline":"comfyui-text2img","input":{"image":"data:image/png;base64,` + payload + `","title":"ref"}}`
	request := httptest.NewRequest(http.MethodPost, "/api/v1/jobs", strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer secret")
	request.Header.Set("Idempotency-Key", "inline-image-1")
	recorder := httptest.NewRecorder()
	application.handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusAccepted {
		t.Fatalf("status = %d body = %s", recorder.Code, recorder.Body.String())
	}
	var job struct {
		Input map[string]any `json:"input"`
	}
	if err := json.NewDecoder(io.LimitReader(recorder.Body, 1<<16)).Decode(&job); err != nil {
		t.Fatal(err)
	}
	reference, _ := job.Input["image"].(string)
	if !strings.HasPrefix(reference, "file:") {
		t.Fatalf("image = %q", job.Input["image"])
	}
	if !jobfiles.Exists(directory, strings.TrimPrefix(reference, "file:")) {
		t.Fatalf("file reference not stored")
	}
}
