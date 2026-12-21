package model

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"math/big"
	"mime"
	"slices"
	"strings"
)

func (p PipelineInput) Revision() string {
	return Pipeline{Name: p.Name, Provider: p.Provider, Kind: p.Kind, Config: p.Config, InputSchema: p.InputSchema, Outputs: p.Outputs}.Digest()
}

func (w DiscoveredWorkflow) Publication(provider Provider) (Publication, error) {
	p := PipelineInput{Name: w.Pipeline, Kind: w.Kind, Provider: provider, Description: w.Description, Config: w.Config, InputSchema: w.InputSchema}
	return p.Publication()
}

// Publication equality includes the usage description. Execution revisions
// deliberately exclude it. Normalize object key order without rounding seeds.
func (p *PipelineInput) Publication() (Publication, error) {
	var config map[string]any
	d := json.NewDecoder(bytes.NewReader(p.Config))
	d.UseNumber()
	if !json.Valid(p.Config) || d.Decode(&config) != nil || config == nil {
		return Publication{}, fmt.Errorf("管线 config 必须是 JSON 对象")
	}
	if _, exists := config["source"]; exists {
		return Publication{}, fmt.Errorf("config 不支持 source 字段")
	}
	p.Config, _ = json.Marshal(config)
	p.Description = strings.TrimSpace(p.Description)
	if p.Description == "" || len([]rune(p.Description)) > 500 {
		return Publication{}, fmt.Errorf("请在 description 中提供 1-500 字的使用说明")
	}
	if err := p.InputSchema.Check(); err != nil {
		return Publication{}, err
	}
	if err := CheckOutputs(p.Outputs); err != nil {
		return Publication{}, err
	}
	body, err := json.Marshal(p)
	if err != nil {
		return Publication{}, err
	}
	return Publication{Name: p.Name, Digest: fmt.Sprintf("%x", sha256.Sum256(body)), Definition: p}, nil
}

// InputSchema is a deliberately small, strict subset of JSON Schema.
// The HTTP decoder rejects unknown keywords, including in nested properties.
type InputSchema struct {
	Type                 string              `json:"type"`
	Properties           map[string]Property `json:"properties,omitempty"`
	Required             []string            `json:"required,omitempty"`
	AdditionalProperties *bool               `json:"additionalProperties,omitempty"`
}
type Property struct {
	Type        string       `json:"type,omitempty"`
	Description string       `json:"description,omitempty"`
	Minimum     *json.Number `json:"minimum,omitempty"`
	Maximum     *json.Number `json:"maximum,omitempty"`
	Enum        []string     `json:"enum,omitempty"`
}
type Output struct {
	MediaType string `json:"mediaType"`
}

func (p Pipeline) Digest() string {
	// Deliberately exclude descriptions, timestamps and revision itself.
	if len(p.Outputs) == 0 {
		p.Outputs = nil
	}
	b, _ := json.Marshal([]any{p.Name, p.Provider, p.Kind, p.Config, p.InputSchema, p.Outputs})
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

func (s *InputSchema) Check() error {
	if s == nil {
		return nil
	}
	if s.Type != "object" {
		return fmt.Errorf("inputSchema.type 必须为 object")
	}
	for _, k := range s.Required {
		if k == "" {
			return fmt.Errorf("required 包含空名称")
		}
	}
	for k, p := range s.Properties {
		if k == "" || !slices.Contains([]string{"", "string", "number", "integer", "boolean", "array", "object"}, p.Type) {
			return fmt.Errorf("参数 %q 类型无效", k)
		}
		if len(p.Enum) > 0 && p.Type != "string" {
			return fmt.Errorf("参数 %s 仅支持字符串枚举", k)
		}
		if p.Minimum != nil || p.Maximum != nil {
			if p.Type != "integer" && p.Type != "number" {
				return fmt.Errorf("%s 的范围仅适用于数字", k)
			}
			if p.Minimum != nil && number(*p.Minimum) == nil || p.Maximum != nil && number(*p.Maximum) == nil {
				return fmt.Errorf("%s 的范围无效", k)
			}
			if p.Minimum != nil && p.Maximum != nil && number(*p.Minimum).Cmp(number(*p.Maximum)) > 0 {
				return fmt.Errorf("%s 的最小值大于最大值", k)
			}
		}
	}
	if s.AdditionalProperties != nil && !*s.AdditionalProperties {
		for _, k := range s.Required {
			if _, ok := s.Properties[k]; !ok {
				return fmt.Errorf("缺少必填参数 %s 的定义", k)
			}
		}
	}
	return nil
}

func number(n json.Number) *big.Rat {
	if len(n) > 128 {
		return nil
	}
	r, _ := new(big.Rat).SetString(n.String())
	return r
}

func (s *InputSchema) Validate(input map[string]any) error {
	if s == nil {
		return nil
	}
	for _, k := range s.Required {
		if _, ok := input[k]; !ok {
			return fmt.Errorf("缺少必填参数 %s", k)
		}
	}
	for k, v := range input {
		p, exists := s.Properties[k]
		if !exists && s.AdditionalProperties != nil && !*s.AdditionalProperties {
			return fmt.Errorf("未知参数 %s", k)
		}
		ok := true
		switch p.Type {
		case "string":
			value, isString := v.(string)
			ok = isString && (len(p.Enum) == 0 || slices.Contains(p.Enum, value))
		case "boolean":
			_, ok = v.(bool)
		case "array":
			_, ok = v.([]any)
		case "object":
			_, ok = v.(map[string]any)
		case "integer", "number":
			n, _ := v.(json.Number)
			r := number(n)
			ok = r != nil && (p.Type != "integer" || r.IsInt()) && (p.Minimum == nil || r.Cmp(number(*p.Minimum)) >= 0) && (p.Maximum == nil || r.Cmp(number(*p.Maximum)) <= 0)
		}
		if !ok {
			return fmt.Errorf("参数 %s 不符合 %s 的类型、范围或枚举限制", k, p.Type)
		}
	}
	return nil
}

func CheckOutputs(outputs []Output) error {
	for _, out := range outputs {
		t, _, err := mime.ParseMediaType(out.MediaType)
		if err != nil || t != out.MediaType || !strings.Contains(t, "/") || strings.Contains(t, "*") {
			return fmt.Errorf("无效的产物 MIME 类型 %q", out.MediaType)
		}
	}
	return nil
}
