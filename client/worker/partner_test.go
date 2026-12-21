package worker

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"mahoujin/contracts/model"
)

func TestPartnerKeyStaysLocal(t *testing.T) {
	t.Setenv("LOCAL_COMFY_KEY", "private-credential")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if r.URL.Path != "/prompt" || !strings.Contains(string(body), `"api_key_comfy_org":"private-credential"`) || r.Header.Get("Authorization") != "" {
			t.Error("invalid request")
		}
		http.Error(w, "private-credential", 400)
	}))
	defer server.Close()
	w, err := New("c", "h", "token", []Resource{{ID: "node", Provider: "comfyui", Enabled: true, BaseURL: server.URL, ComfyKeyEnv: "LOCAL_COMFY_KEY", Definitions: []model.PipelineInput{{Name: "approved", Kind: "image", Provider: "comfyui", Description: "Test", InputSchema: &model.InputSchema{Type: "object"}, Config: json.RawMessage(`{"workflow":{"1":{"class_type":"Test","inputs":{}}}}`)}}}})
	if err != nil {
		t.Fatal(err)
	}
	beat, _ := json.Marshal(w.Resources())
	got := invoke(w, "submit", "token", w.Resources()[0].Binding, `{"pipeline":{"provider":"comfyui","name":"approved","kind":"image","inputSchema":{"type":"object"},"config":{"workflow":{"1":{"class_type":"Test","inputs":{}}}}},"jobId":"job","input":{}}`)
	if !strings.Contains(got.Body.String(), "redacted") {
		t.Fatal(got.Body)
	}
	for _, s := range []string{"private-credential", server.URL, "LOCAL_COMFY_KEY"} {
		if strings.Contains(string(beat)+got.Body.String(), s) {
			t.Error("private setting leaked")
		}
	}
}
