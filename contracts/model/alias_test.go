package model

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestAliasIsPublicationMetadata(t *testing.T) {
	base := func(alias string) PipelineInput {
		return PipelineInput{
			Name: "demo", Alias: alias, Kind: "image", Provider: ProviderComfyUI, Description: "用途说明",
			Config: json.RawMessage(`{"workflow":{"1":{"class_type":"Test","inputs":{}}}}`),
		}
	}
	a := base(" 文生图 ")
	pa, err := a.Publication()
	if err != nil {
		t.Fatal(err)
	}
	if a.Alias != "文生图" || pa.Definition.Alias != "文生图" {
		t.Fatal("alias not trimmed")
	}
	b := base("")
	pb, err := b.Publication()
	if err != nil {
		t.Fatal(err)
	}
	if pa.Definition.Revision() != pb.Definition.Revision() || pa.Digest == pb.Digest {
		t.Fatal("alias must affect publication but not execution revision")
	}
	c := base("图像生成")
	pc, err := c.Publication()
	if err != nil {
		t.Fatal(err)
	}
	if pc.Definition.Revision() != pa.Definition.Revision() || pc.Digest == pa.Digest {
		t.Fatal("alias change must publish a new definition without changing the revision")
	}
	long := base(strings.Repeat("字", 81))
	if _, err := long.Publication(); err == nil || !strings.Contains(err.Error(), "alias") {
		t.Fatalf("alias over 80 runes accepted: %v", err)
	}
}
