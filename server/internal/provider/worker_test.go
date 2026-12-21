package provider

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestWorkerHTTPClientAuthenticatesOnlyAgentPaths(t *testing.T) {
	seen := make(map[string]string)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		seen[request.URL.Path] = request.Header.Get("Authorization")
		_, _ = io.WriteString(writer, "ok")
	}))
	defer server.Close()
	client := NewWorkerHTTPClient("client-secret")
	for _, route := range []string{"/worker/v1/resources/comfyui/system_stats", "/system_stats"} {
		response, err := client.Get(server.URL + route)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, response.Body)
		response.Body.Close()
	}
	if seen["/worker/v1/resources/comfyui/system_stats"] != "Bearer client-secret" {
		t.Fatalf("agent request was not authenticated: %q", seen["/worker/v1/resources/comfyui/system_stats"])
	}
	if seen["/system_stats"] != "" {
		t.Fatalf("client token leaked to a direct endpoint: %q", seen["/system_stats"])
	}
}

func TestWorkerHTTPClientWithoutTokenDoesNotAuthenticate(t *testing.T) {
	seen := ""
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		seen = request.Header.Get("Authorization")
	}))
	defer server.Close()
	response, err := NewWorkerHTTPClient("").Get(server.URL + "/worker/v1/resources/comfyui/system_stats")
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if seen != "" {
		t.Fatalf("empty client token produced an Authorization header: %q", seen)
	}
}
