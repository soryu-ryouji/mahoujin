package provider

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	wire "mahoujin/contracts/provider"
	"mahoujin/server/internal/model"
)

func TestProgressWaitAcceptsLegacyWorkerResponse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Accept") != wire.WaitStream {
			t.Error("wait did not request progress")
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"artifacts":[{"name":"ok.png"}]}`)
	}))
	defer srv.Close()
	remote := &Remote{http: srv.Client()}
	node := model.Node{ClientID: "c", Binding: "binding", BaseURL: srv.URL}
	ctx := wire.WithProgress(WithJobID(t.Context(), "job"), "job", func(wire.Progress) { t.Error("unexpected progress") })
	outputs, err := remote.Wait(ctx, node, "remote")
	if err != nil || len(outputs) != 1 || outputs[0].Name != "ok.png" {
		t.Fatalf("outputs=%v err=%v", outputs, err)
	}
}

func TestWaitStreamRequiresResultAndPreservesErrorCode(t *testing.T) {
	const steps = `{"progress":{"value":2,"max":1}}
{"progress":{"node":"4","value":5,"max":5}}
`
	var got []wire.Progress
	_, err := readWaitStream(strings.NewReader(steps), func(p wire.Progress) { got = append(got, p) })
	if err == nil || IsRemoteStatus(err) || len(got) != 1 || got[0].Node != "4" {
		t.Fatalf("truncated wait: progress=%+v err=%v", got, err)
	}
	_, err = readWaitStream(strings.NewReader(steps+`{"result":{"code":"terminal","error":"failed"}}`), nil)
	if !IsRemoteStatus(err) || err.Error() != "failed" {
		t.Fatalf("expected remote failure, got %v", err)
	}
}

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
