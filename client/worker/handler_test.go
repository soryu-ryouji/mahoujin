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

func TestPublicationRestrictsExecutionToPublishedConfiguration(t *testing.T) {
	def := model.PipelineInput{Name: "demo", Kind: "audio", Provider: "http-job", Description: "输入文本生成音频", Config: json.RawMessage(`{"model":"tts"}`)}
	w, err := New("a", "host", "token", []Resource{{ID: "node", Enabled: true, BaseURL: "http://localhost", Provider: "http-job",
		Definitions: []model.PipelineInput{def}}})
	if err != nil {
		t.Fatal(err)
	}
	r := w.Resources()[0]
	r.Publications[0].Definition.Config = json.RawMessage(`{"model":"wrong"}`)
	for _, modelName := range []string{"tts", "wrong"} {
		p := model.Pipeline{Name: "demo", Kind: "audio", Provider: "http-job", Config: json.RawMessage(`{"model":"` + modelName + `"}`)}
		if w.byID["node"].allows(p) != (modelName == "tts") {
			t.Fatalf("unexpected authorization for model %s", modelName)
		}
	}
}

func TestResourceEnforcesLocalPolicy(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Errorf("unexpected call: %s", r.URL) }))
	defer upstream.Close()
	upload := false
	w, err := New("c", "h", "secret", []Resource{{ID: "node", BaseURL: upstream.URL, Enabled: true, Provider: "http-job", Kinds: []model.PipelineKind{"audio"}, Capacity: 2, Definitions: []model.PipelineInput{{Name: "voice", Kind: "audio", Provider: "http-job", Description: "Test", Config: json.RawMessage(`{"model":"x"}`)}}, AllowFileUpload: &upload}})
	if err != nil {
		t.Fatal(err)
	}
	r := w.Resources()[0]
	r.Publications[0].Name = "other"
	r.Capability.Kinds[0] = "image"
	if r.Capacity != 2 || r.Capability.Target != "slots" || r.Capability.FileUpload {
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
		{Provider: "http-job", TokenEnv: "NO_SUCH_SECRET"},
		{Provider: "comfyui", ComfyKeyEnv: "KEY"},
	} {
		r.ID = "node"
		r.BaseURL = "https://example.test"
		r.Enabled = true
		r.Definitions = []model.PipelineInput{{Name: "foo", Kind: "audio", Provider: model.Provider(r.Provider), Description: "Test", Config: json.RawMessage(`{"model":"x"}`)}}
		if _, err := New("c", "h", "secret", []Resource{r}); err == nil {
			t.Errorf("accepted %+v", r)
		}
	}
}

func TestAssignedTemplateCannotBeReplacedByRequest(t *testing.T) {
	graph := json.RawMessage(`{"workflow":{"1":{"class_type":"Example","inputs":{"text":"{{prompt}}"}}}}`)
	p := model.Pipeline{Name: "voice", Provider: "comfyui", Kind: "audio", Config: graph}
	def := model.PipelineInput{Name: p.Name, Provider: p.Provider, Kind: p.Kind, Config: graph, Description: "assigned"}
	pub, err := def.Publication()
	if err != nil {
		t.Fatal(err)
	}
	p.Config = pub.Definition.Config
	b := binding{public: model.ClientResource{Publications: []model.Publication{pub}}}
	if !b.allows(p) {
		t.Fatal("original rejected")
	}
	for _, field := range []string{"graph", "name", "kind"} {
		changed := p
		switch field {
		case "graph":
			changed.Config = json.RawMessage(strings.Replace(string(graph), "Example", "Replaced", 1))
		case "name":
			changed.Name = "other"
		case "kind":
			changed.Kind = "image"
		}
		if b.allows(changed) {
			t.Fatal("accepted modified " + field)
		}
	}
}
