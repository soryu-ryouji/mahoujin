package comfyui

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"mahoujin/contracts/model"
)

func TestCheckDeploymentRequiresInstalledNodesAndModels(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/object_info" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		fmt.Fprint(w, `{"Loader":{"input":{"required":{"unet_name":["COMBO",{"options":["model.gguf"]}]},"optional":{"vae_name":[["vae.safetensors"]]}}}}`)
	}))
	defer srv.Close()
	for _, tc := range []struct{ class, model, vae, missing string }{
		{"Loader", "model.gguf", "vae.safetensors", ""},
		{"Plugin", "model.gguf", "vae.safetensors", "Plugin"},
		{"Loader", "absent.gguf", "vae.safetensors", "absent.gguf"},
		{"Loader", "model.gguf", "other.safetensors", "other.safetensors"},
	} {
		data := fmt.Sprintf(`{"workflow":{"1":{"class_type":%q,"inputs":{"unet_name":%q,"vae_name":%q}}}}`, tc.class, tc.model, tc.vae)
		err := CheckDeployment(t.Context(), srv.URL, []model.PipelineInput{{Config: json.RawMessage(data)}})
		if tc.missing == "" && err != nil || tc.missing != "" && (err == nil || !strings.Contains(err.Error(), tc.missing)) {
			t.Errorf("%+v: %v", tc, err)
		}
	}
}
