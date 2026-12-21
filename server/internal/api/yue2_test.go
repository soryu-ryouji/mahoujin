package api

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"mahoujin/server/internal/model"
	"mahoujin/server/internal/store"
)

func TestRetirementOnlyReattachesExistingPipeline(t *testing.T) {
	storage, err := store.Open(filepath.Join(t.TempDir(), "drain.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer storage.Close()
	app := New(storage, nil, "secret", "", nil)
	app.SetClientToken("client-secret")
	heartbeat := func() model.Node {
		t.Helper()
		body := `{"clientId":"pc","hostId":"pc","agentUrl":"http://127.0.0.1:9100","resources":[{"id":"old","provider":"yue2","baseUrl":"http://127.0.0.1:8000","autoPipelines":true,"enabled":true}]}`
		response := performRequest(app, http.MethodPost, "/api/v1/client/heartbeat", body, "client-secret")
		assertStatus(t, response, http.StatusOK)
		var result struct{ Resources []model.Node }
		if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil || len(result.Resources) != 1 {
			t.Fatalf("heartbeat: %s err=%v", response.Body, err)
		}
		return result.Resources[0]
	}
	if node := heartbeat(); len(node.Pipelines) != 0 {
		t.Fatalf("unexpected pipelines: %v", node.Pipelines)
	}
	if pipelines, err := storage.ListPipelines(t.Context()); err != nil || len(pipelines) != 0 {
		t.Fatalf("heartbeat created pipelines: %v err=%v", pipelines, err)
	}
	now := time.Now()
	if err := storage.CreatePipeline(t.Context(), model.Pipeline{Name: "yue2-song", Provider: model.ProviderYuE2,
		Kind: model.PipelineKindAudio, Config: []byte(`{}`), CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if node := heartbeat(); !slices.Contains(node.Pipelines, "yue2-song") {
		t.Fatalf("old queue lost its node: %+v", node)
	}
}
