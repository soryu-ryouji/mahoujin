package comfyui

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestExpandWorkflowPreservesTypesAndNumbers(t *testing.T) {
	config := []byte(`{"workflow":{"1":{"class_type":"Test","inputs":{"seed":"{{seed}}","width":"{{width}}","text":"prefix {{prompt}}","flags":["{{enabled}}"]}}}}`)
	input := []byte(`{"seed":9007199254740993,"width":768,"prompt":"hello","enabled":true}`)
	expanded, err := ExpandWorkflow(config, input)
	if err != nil {
		t.Fatal(err)
	}
	text := string(expanded)
	for _, expected := range []string{`"seed":9007199254740993`, `"width":768`, `"text":"prefix hello"`, `"flags":[true]`} {
		if !strings.Contains(text, expected) {
			t.Errorf("expanded workflow %s does not contain %s", text, expected)
		}
	}
	var decoded map[string]any
	if err := json.Unmarshal(expanded, &decoded); err != nil {
		t.Fatal(err)
	}
}

func TestExpandWorkflowRejectsMissingInput(t *testing.T) {
	config := []byte(`{"workflow":{"1":{"inputs":{"text":"{{prompt}}"}}}}`)
	if _, err := ExpandWorkflow(config, []byte(`{}`)); err == nil || !strings.Contains(err.Error(), "prompt") {
		t.Fatalf("expected missing prompt error, got %v", err)
	}
}

func TestValidateConfigRequiresWorkflow(t *testing.T) {
	if err := ValidateConfig([]byte(`{}`)); err == nil {
		t.Fatal("expected missing workflow error")
	}
	if err := ValidateConfig([]byte(`{"workflow":{"1":{"class_type":"Test","inputs":{}}}}`)); err != nil {
		t.Fatalf("expected valid config, got %v", err)
	}
}
