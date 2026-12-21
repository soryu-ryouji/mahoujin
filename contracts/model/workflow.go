package model

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// ComfyUIPlaceholder is shared by catalog validation and runtime expansion.
const ComfyUIPlaceholder = `\{\{\s*([a-zA-Z0-9_.-]+)\s*\}\}`

var placeholder = regexp.MustCompile(ComfyUIPlaceholder)

// PrepareWorkflow is called by the Server before the definition is hashed.
// Only infer required input names, never types. Preserve the raw JSON so
// workflow seeds and other large integers retain their exact values.
func (p *PipelineInput) PrepareWorkflow() error {
	var cfg struct {
		Workflow map[string]struct {
			Class  string         `json:"class_type"`
			Inputs map[string]any `json:"inputs"`
		} `json:"workflow"`
	}
	if json.Unmarshal(p.Config, &cfg) != nil || len(cfg.Workflow) == 0 {
		return errors.New("需要 ComfyUI API Format 工作流")
	}
	names := map[string]bool{}
	var visit func(any)
	visit = func(v any) {
		switch x := v.(type) {
		case map[string]any:
			for _, child := range x {
				visit(child)
			}
		case []any:
			for _, child := range x {
				visit(child)
			}
		case string:
			for _, m := range placeholder.FindAllStringSubmatch(x, -1) {
				names[m[1]] = true
			}
		}
	}

	for id, n := range cfg.Workflow {
		if id == "" || strings.TrimSpace(n.Class) == "" || n.Inputs == nil {
			return fmt.Errorf("ComfyUI 节点 %q 缺少 class_type 或 inputs", id)
		}
		visit(n.Inputs)
	}
	if p.InputSchema == nil {
		p.InputSchema = &InputSchema{Type: "object"}
	}
	var missing []string
	for name := range names {
		if !slices.Contains(p.InputSchema.Required, name) {
			missing = append(missing, name)
		}
	}
	slices.Sort(missing)
	p.InputSchema.Required = append(p.InputSchema.Required, missing...)
	return p.InputSchema.Check()
}
