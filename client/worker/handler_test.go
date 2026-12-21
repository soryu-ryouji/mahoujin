package worker

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"mahoujin/contracts/model"
	"mahoujin/contracts/provider"
)

func invoke(w *Worker, op, token, binding, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", provider.Prefix+"node/"+op, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set(provider.BindingHeader, binding)
	out := httptest.NewRecorder()
	w.ServeHTTP(out, req)
	return out
}

func TestResourceEnforcesLocalPolicy(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Errorf("unexpected call: %s", r.URL) }))
	defer upstream.Close()
	upload := false
	w, err := New("c", "h", "secret", []Resource{{ID: "node", BaseURL: upstream.URL, Enabled: true, Provider: "http-job", Kinds: []model.PipelineKind{"audio"}, Capacity: 2, Pipelines: []string{"voice"}, AllowFileUpload: &upload}})
	if err != nil {
		t.Fatal(err)
	}
	r := w.Resources()[0]
	r.Pipelines[0] = "other"
	r.Capability.Kinds[0] = "image"
	if r.Capacity != 2 || r.Capability.Target != "slots" || r.Capability.FileUpload || r.Capability.Discovery {
		t.Fatal(r)
	}
	if got := invoke(w, "check", "bad", r.Binding, "{}"); got.Code != 401 {
		t.Fatal(got.Code)
	}
	if got := invoke(w, "check", "secret", "stale", "{}"); got.Code != 409 {
		t.Fatal(got.Code)
	}
	for op, body := range map[string]string{
		"submit":   `{"pipeline":{"provider":"http-job","kind":"image","name":"voice","config":{"model":"x"}},"jobId":"j","input":{}}`,
		"validate": `{"pipeline":{"provider":"http-job","kind":"audio","name":"other","config":{"model":"x"}}}`,
		"upload":   "test", "discover": "{}", "workflow": "{}", "prompt": "{}",
	} {
		got := invoke(w, op, "secret", r.Binding, body)
		var resp provider.Response
		if json.Unmarshal(got.Body.Bytes(), &resp) != nil || !provider.IsSafe(resp.Err()) {
			t.Errorf("%s: %s", op, got.Body)
		}
	}
}

func TestUnsupportedConfigFailsClosed(t *testing.T) {
	for _, r := range []Resource{
		{Provider: "unknown"}, {Provider: "comfyui", Capacity: 2}, {Provider: "comfyui", Kinds: []model.PipelineKind{"video"}},
		{Provider: "http-job", AutoPipelines: true}, {Provider: "http-job", TokenEnv: "NO_SUCH_SECRET"}, {Provider: "http-job", AllowWorkflowWrite: true},
		{Provider: "comfyui", ComfyKeyEnv: "KEY", AutoPipelines: true},
	} {
		r.ID = "node"
		r.BaseURL = "https://example.test"
		r.Enabled = true
		r.Pipelines = []string{"foo"}
		if _, err := New("c", "h", "secret", []Resource{r}); err == nil {
			t.Errorf("accepted %+v", r)
		}
	}
}

func TestDiscoveredTemplateCannotBeReplacedByServer(t *testing.T) {
	graph := json.RawMessage(`{"workflow":{"1":{"class_type":"Example","inputs":{"text":"{{prompt}}"}}}}`)
	b := binding{public: model.ClientResource{AutoPipelines: true}, workflows: map[string]string{"workflows/voice.json": fingerprint("audio", graph)}}
	p := model.Pipeline{Provider: "comfyui", Kind: "audio", Config: json.RawMessage(`{"source":{"provider":"comfyui","path":"workflows/voice.json"},"workflow":{"1":{"class_type":"Example","inputs":{"text":"{{prompt}}"}}}}`)}
	if !b.allows(t.Context(), p) {
		t.Fatal("discovered graph rejected")
	}
	for _, pair := range [][2]string{{"Example", "Replacement"}, {"voice.json", "other.json"}, {"comfyui", "other"}} {
		changed := p
		changed.Config = json.RawMessage(strings.Replace(string(p.Config), pair[0], pair[1], 1))
		if b.allows(t.Context(), changed) {
			t.Fatalf("accepted a changed workflow: %s", changed.Config)
		}
	}
}
