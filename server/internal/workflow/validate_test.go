package workflow

import (
	"strings"
	"testing"
)

func TestValidateAPI(t *testing.T) {
	valid := []byte(`{"1":{"class_type":"CheckpointLoaderSimple","inputs":{"ckpt_name":"model.safetensors"}}}`)
	if err := ValidateAPI(valid); err != nil {
		t.Fatalf("ValidateAPI(valid) = %v", err)
	}
	invalid := []struct {
		name string
		data string
		want string
	}{
		{name: "empty", data: `{}`, want: "不能为空"},
		{name: "ui format", data: `{"nodes":[],"links":[]}`, want: "UI Format"},
		{name: "missing class type", data: `{"1":{"inputs":{}}}`, want: "class_type"},
		{name: "missing inputs", data: `{"1":{"class_type":"Test"}}`, want: "inputs"},
		{name: "inputs not object", data: `{"1":{"class_type":"Test","inputs":[]}}`, want: "inputs"},
	}
	for _, test := range invalid {
		t.Run(test.name, func(t *testing.T) {
			err := ValidateAPI([]byte(test.data))
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("ValidateAPI() error = %v, want %q", err, test.want)
			}
		})
	}
}
