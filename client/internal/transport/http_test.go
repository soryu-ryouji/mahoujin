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
	"mahoujin/contracts/bundle"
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
	if payload.Proof != bundle.ReportProof(payload.ClientID, payload.HostID, payload.WorkerURL, payload.Hello, payload.Sync) {
		t.Fatal("example heartbeat proof does not match the v1 contract")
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
		if request.URL.Path != bundle.HeartbeatPath || request.Header.Get("Authorization") != "Bearer secret" {
			t.Errorf("unexpected request: %s, %s", request.URL.Path, request.Header.Get("Authorization"))
		}
		var payload heartbeat.Payload
		if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
			t.Error(err)
		}
		if payload.HostID != "host-a" || len(payload.GPUs) != 1 || *payload.GPUs[0].Utilization != utilization {
			t.Errorf("payload = %#v", payload)
		}
		if payload.Sync == nil || payload.Sync.Resource != "comfyui" || payload.WorkerURL != "http://192.168.1.11:9100" {
			t.Errorf("sync = %#v, workerUrl = %q", payload.Sync, payload.WorkerURL)
		}
		writer.Write([]byte(`{"resources":[],"warnings":["管线 image 不存在"]}`))
	}))
	defer server.Close()
	payload := heartbeat.Payload{
		ClientID: "client-a", HostID: "host-a", WorkerURL: "http://192.168.1.11:9100",
		GPUs: []heartbeat.GPUMetrics{{Index: 0, Utilization: &utilization}},
		Sync: &bundle.Inventory{Resource: "comfyui"},
	}
	result, err := PostHeartbeat(context.Background(), server.Client(), server.URL, "secret", payload)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Warnings) != 1 {
		t.Fatalf("warnings = %#v", result.Warnings)
	}
}
