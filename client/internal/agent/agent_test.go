package agent

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"mahoujin/client/internal/resource"
)

type capturedRequest struct {
	method string
	path   string
	query  string
	auth   string
	body   string
}

func TestAgentProxiesResourceRequests(t *testing.T) {
	captured := capturedRequest{}
	backend := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		captured.method = request.Method
		captured.path = request.URL.Path
		captured.query = request.URL.RawQuery
		captured.auth = request.Header.Get("Authorization")
		body, _ := io.ReadAll(request.Body)
		captured.body = string(body)
		writer.Header().Set("X-Backend", "yes")
		writer.WriteHeader(http.StatusCreated)
		_, _ = writer.Write([]byte("backend-body"))
	}))
	defer backend.Close()
	agent, err := New("client-a", "host-a", "secret", []resource.Resource{{
		ID: "comfyui", Name: "ComfyUI", Provider: "comfyui", BaseURL: backend.URL + "/base", Enabled: true,
	}})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(agent)
	defer server.Close()

	request, _ := http.NewRequest(http.MethodPost, server.URL+"/agent/v1/resources/comfyui/prompt?x=1", strings.NewReader(`{"prompt":{}}`))
	request.Header.Set("Authorization", "Bearer secret")
	request.Header.Set("Content-Type", "application/json")
	response, err := server.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, _ := io.ReadAll(response.Body)
	if response.StatusCode != http.StatusCreated || string(body) != "backend-body" {
		t.Fatalf("response = %d %q", response.StatusCode, body)
	}
	if captured.method != http.MethodPost || captured.path != "/base/prompt" || captured.query != "x=1" {
		t.Fatalf("request = %#v", captured)
	}
	if captured.auth != "" {
		t.Fatalf("client token leaked to the resource: %q", captured.auth)
	}
	if captured.body != `{"prompt":{}}` {
		t.Fatalf("body = %q", captured.body)
	}
	if response.Header.Get("X-Backend") != "yes" {
		t.Fatalf("response headers were not forwarded: %v", response.Header)
	}
}

func TestAgentPreservesEncodedSlashes(t *testing.T) {
	escapedPath := ""
	backend := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		escapedPath = request.URL.EscapedPath()
		if escapedPath != "/api/userdata/workflows%2Fqwen_image_2_1_t2i_gguf.json" {
			http.NotFound(writer, request)
			return
		}
		_, _ = writer.Write([]byte("workflow"))
	}))
	defer backend.Close()
	agent, err := New("client-a", "host-a", "secret", []resource.Resource{{
		ID: "comfyui", Name: "ComfyUI", Provider: "comfyui", BaseURL: backend.URL, Enabled: true,
	}})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(agent)
	defer server.Close()

	request, _ := http.NewRequest(http.MethodGet, server.URL+"/agent/v1/resources/comfyui/api/userdata/workflows%2Fqwen_image_2_1_t2i_gguf.json", nil)
	request.Header.Set("Authorization", "Bearer secret")
	response, err := server.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, escaped path = %q", response.StatusCode, escapedPath)
	}
	if escapedPath != "/api/userdata/workflows%2Fqwen_image_2_1_t2i_gguf.json" {
		t.Fatalf("escaped path = %q", escapedPath)
	}
}

func TestAgentRejectsUnauthorizedUnknownAndDisabled(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		_, _ = writer.Write([]byte("ok"))
	}))
	defer backend.Close()
	agent, err := New("client-a", "host-a", "secret", []resource.Resource{
		{ID: "enabled", Name: "Enabled", Provider: "comfyui", BaseURL: backend.URL, Enabled: true},
		{ID: "disabled", Name: "Disabled", Provider: "comfyui", BaseURL: backend.URL, Enabled: false},
	})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(agent)
	defer server.Close()

	authorized := func(path string) *http.Request {
		request, _ := http.NewRequest(http.MethodGet, server.URL+path, nil)
		request.Header.Set("Authorization", "Bearer secret")
		return request
	}
	response, err := server.Client().Do(authorized("/agent/v1/resources/unknown/system_stats"))
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown resource status = %d", response.StatusCode)
	}
	response, err = server.Client().Do(authorized("/agent/v1/resources/disabled/system_stats"))
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("disabled resource status = %d", response.StatusCode)
	}
	response, err = server.Client().Get(server.URL + "/agent/v1/resources/enabled/system_stats")
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("missing token status = %d", response.StatusCode)
	}
}

func TestAgentInfo(t *testing.T) {
	agent, err := New("client-a", "host-a", "secret", []resource.Resource{{
		ID: "comfyui", Name: "ComfyUI", Provider: "comfyui", BaseURL: "http://127.0.0.1:8188", Pipelines: []string{"image"}, Enabled: true,
	}})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(agent)
	defer server.Close()
	request, _ := http.NewRequest(http.MethodGet, server.URL+"/agent/v1/info", nil)
	request.Header.Set("Authorization", "Bearer secret")
	response, err := server.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", response.StatusCode)
	}
}

func TestJoinURLPath(t *testing.T) {
	for _, test := range []struct{ base, suffix, want string }{
		{"", "/system_stats", "/system_stats"},
		{"/", "/system_stats", "/system_stats"},
		{"/base", "/system_stats", "/base/system_stats"},
		{"/base/", "/history/1", "/base/history/1"},
		{"/base", "", "/base/"},
	} {
		if got := joinURLPath(test.base, test.suffix); got != test.want {
			t.Fatalf("joinURLPath(%q, %q) = %q, want %q", test.base, test.suffix, got, test.want)
		}
	}
}
