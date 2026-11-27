package comfyui

import (
	"testing"

	"mahoujin/server/internal/model"
)

func TestPipelineKindDetects3DOutputNodes(t *testing.T) {
	config := []byte(`{"workflow":{
		"1":{"class_type":"LoadImage","inputs":{"image":"a.png"}},
		"2":{"class_type":"Trellis2ShapeStage","inputs":{}},
		"3":{"class_type":"Save3DAdvanced","inputs":{"filename_prefix":"3d/ComfyUI"}}
	}}`)
	if kind := PipelineKind(config); kind != model.PipelineKind3D {
		t.Fatalf("kind = %q, want %q", kind, model.PipelineKind3D)
	}
}

func TestPipelineKindDefaultsToImage(t *testing.T) {
	cases := map[string][]byte{
		"image workflow": []byte(`{"workflow":{"1":{"class_type":"SaveImage","inputs":{}}}}`),
		"no workflow":    []byte(`{}`),
		"invalid json":   []byte(`{`),
	}
	for name, config := range cases {
		if kind := PipelineKind(config); kind != model.PipelineKindImage {
			t.Fatalf("%s: kind = %q, want %q", name, kind, model.PipelineKindImage)
		}
	}
}
