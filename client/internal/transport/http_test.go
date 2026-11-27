package transport

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"testing"

	"mahoujin/client/internal/heartbeat"
	"mahoujin/client/internal/resource"
)

func TestHeartbeatContractExample(t *testing.T) {
	data, err := os.ReadFile("../../../contracts/client-heartbeat.v1.example.json")
	if err != nil {
		t.Fatal(err)
	}
	var payload heartbeat.Payload
	if err := json.Unmarshal(data, &payload); err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	var expected, actual any
	if err := json.Unmarshal(data, &expected); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(encoded, &actual); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(actual, expected) {
		t.Fatalf("client DTO changed the contract:\nactual: %s\nwant: %s", encoded, data)
	}
}

func TestPostHeartbeat(t *testing.T) {
	utilization := 42.0
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/api/v1/client/heartbeat" || request.Header.Get("Authorization") != "Bearer secret" {
			t.Errorf("unexpected request: %s, %s", request.URL.Path, request.Header.Get("Authorization"))
		}
		var payload heartbeat.Payload
		if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
			t.Error(err)
		}
		if payload.HostID != "host-a" || len(payload.GPUs) != 1 || *payload.GPUs[0].Utilization != utilization {
			t.Errorf("payload = %#v", payload)
		}
		if len(payload.Resources) != 1 || payload.Resources[0].ID != "comfyui" || payload.AgentURL != "http://192.168.1.11:9100" ||
			!payload.Resources[0].AutoPipelines {
			t.Errorf("resources = %#v, agentUrl = %q", payload.Resources, payload.AgentURL)
		}
		writer.Write([]byte(`{"resources":[],"warnings":["管线 image 不存在"]}`))
	}))
	defer server.Close()
	payload := heartbeat.Payload{
		ClientID: "client-a", HostID: "host-a", AgentURL: "http://192.168.1.11:9100",
		GPUs:      []heartbeat.GPUMetrics{{Index: 0, Utilization: &utilization}},
		Resources: []resource.Resource{{ID: "comfyui", Name: "ComfyUI", Provider: "comfyui", BaseURL: "http://127.0.0.1:8188", Pipelines: []string{"image"}, AutoPipelines: true, Enabled: true}},
	}
	result, err := PostHeartbeat(context.Background(), server.Client(), server.URL, "secret", payload)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Warnings) != 1 {
		t.Fatalf("warnings = %#v", result.Warnings)
	}
}
