package comfyui

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"mahoujin/server/internal/model"
)

func TestSaveWorkflowUsesEncodedUserdataPath(t *testing.T) {
	var method, escapedPath, query, body string
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		method = request.Method
		escapedPath = request.URL.EscapedPath()
		query = request.URL.RawQuery
		data, _ := io.ReadAll(request.Body)
		body = string(data)
		writer.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	client := &Client{}
	workflow := []byte(`{"1":{"class_type":"CheckpointLoaderSimple","inputs":{"ckpt_name":"model.safetensors"}}}`)
	if err := client.SaveWorkflow(context.Background(), model.Node{BaseURL: server.URL}, "ai-image.json", workflow, true); err != nil {
		t.Fatal(err)
	}
	if method != http.MethodPost || escapedPath != "/api/userdata/workflows%2Fai-image.json" || query != "overwrite=true" {
		t.Fatalf("request = method %q path %q query %q", method, escapedPath, query)
	}
	if body != string(workflow) {
		t.Fatalf("body = %q", body)
	}
}

func TestSaveWorkflowConflict(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.WriteHeader(http.StatusConflict)
	}))
	defer server.Close()
	client := &Client{}
	err := client.SaveWorkflow(context.Background(), model.Node{BaseURL: server.URL}, "ai-image.json", []byte(`{"1":{"class_type":"Test","inputs":{}}}`), false)
	if !errors.Is(err, ErrWorkflowExists) {
		t.Fatalf("SaveWorkflow() error = %v", err)
	}
}
