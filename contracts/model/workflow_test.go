package model

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestServerPreparesWorkflowBeforeSigning(t *testing.T) {
	cfg := json.RawMessage(`{"workflow":{"1":{"class_type":"Loader","inputs":{"key":"prefix-{{ z }}","more":["{{a}}","{{a}}","{{prompt}}"],"seed":18446744073709551615}}}}`)
	p := PipelineInput{Name: "test", Description: "central", Kind: "image", Provider: ProviderComfyUI, Config: cfg, InputSchema: &InputSchema{Type: "object", Required: []string{"prompt"}}}
	for range 2 {
		if err := p.PrepareWorkflow(); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(p.InputSchema.Required, []string{"prompt", "a", "z"}) {
			t.Fatal(p.InputSchema)
		}
		if _, err := p.Publication(); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(p.Config), "18446744073709551615") {
			t.Fatal("seed rounded")
		}
	}
	deny := false
	p.InputSchema = &InputSchema{Type: "object", AdditionalProperties: &deny}
	if p.PrepareWorkflow() == nil {
		t.Fatal("closed schema allowed undeclared placeholder")
	}
	for _, cfg := range []string{`{}`, `{"workflow":{"nodes":[],"links":[]}}`, `{"workflow":{"1":{"inputs":{}}}}`, `{"workflow":{"1":{"class_type":"Test"}}}`} {
		bad := PipelineInput{Config: json.RawMessage(cfg)}
		if bad.PrepareWorkflow() == nil {
			t.Fatal("accepted invalid workflow", cfg)
		}
	}
}
