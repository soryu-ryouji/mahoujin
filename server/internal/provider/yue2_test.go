package provider

import "testing"

func TestMergeYuERequestDropsDisplayTitle(t *testing.T) {
	merged, err := mergeYuERequest(
		[]byte(`{"cot":"full"}`),
		[]byte(`{"title":"雨停之后","style":"city pop","seed":42}`),
	)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := merged["title"]; ok {
		t.Fatalf("title must not be sent to YuE2: %#v", merged)
	}
	if merged["style"] != "city pop" || merged["output_format"] != "mp3" {
		t.Fatalf("merged request = %#v", merged)
	}
}
