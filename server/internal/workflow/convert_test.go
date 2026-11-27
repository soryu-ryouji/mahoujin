package workflow

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func loadFixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestConvertUIWorkflow(t *testing.T) {
	var info map[string]ObjectInfo
	if err := json.Unmarshal(loadFixture(t, "object_info.json"), &info); err != nil {
		t.Fatal(err)
	}
	result, err := ConvertUI(loadFixture(t, "ui.json"), info)
	if err != nil {
		t.Fatal(err)
	}
	var expected map[string]any
	if err := json.Unmarshal(loadFixture(t, "api.json"), &expected); err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(result.Workflow)
	if err != nil {
		t.Fatal(err)
	}
	var actual map[string]any
	if err := json.Unmarshal(encoded, &actual); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(actual, expected) {
		pretty, _ := json.MarshalIndent(result.Workflow, "", "  ")
		t.Fatalf("converted workflow mismatch:\n%s", pretty)
	}
	if result.Converted != 3 || len(result.Skipped) != 2 {
		t.Fatalf("counts = converted %d, skipped %v", result.Converted, result.Skipped)
	}
	if len(result.Warnings) != 0 {
		t.Fatalf("unexpected warnings: %v", result.Warnings)
	}
}

func TestConvertUIRejectsMuteAndBypass(t *testing.T) {
	data := []byte(`{"nodes":[{"id":1,"type":"KSampler","mode":4,"inputs":[],"widgets_values_named":{}}],"links":[]}`)
	_, err := ConvertUI(data, nil)
	if err == nil || !strings.Contains(err.Error(), "mode=4") {
		t.Fatalf("ConvertUI() error = %v", err)
	}
}

func TestConvertUIRejectsOldUIWithoutNamedWidgets(t *testing.T) {
	data := []byte(`{"nodes":[{"id":1,"type":"KSampler","mode":0,"inputs":[],"widgets_values":[0]}],"links":[]}`)
	info := map[string]ObjectInfo{}
	var parsed ObjectInfo
	if err := json.Unmarshal([]byte(`{"input":{"required":{"seed":["INT"]}}}`), &parsed); err != nil {
		t.Fatal(err)
	}
	info["KSampler"] = parsed
	_, err := ConvertUI(data, info)
	if err == nil || !strings.Contains(err.Error(), "widgets_values_named") {
		t.Fatalf("ConvertUI() error = %v", err)
	}
}

func TestConvertUIWithoutObjectInfoWarns(t *testing.T) {
	result, err := ConvertUI(loadFixture(t, "ui.json"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Warnings) == 0 || !strings.Contains(result.Warnings[0], "object_info") {
		t.Fatalf("warnings = %v", result.Warnings)
	}
}
