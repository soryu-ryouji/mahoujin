package comfyui

import (
	"encoding/json"

	"mahoujin/server/internal/model"
)

// threeDDeliveryNodes 是会把 3D 文件写进 ComfyUI 输出目录、并出现在 history
// "3d" 字段里的节点。工作流含其中任一个就按 3D 管线处理。
var threeDDeliveryNodes = map[string]struct{}{
	"Save3DAdvanced":       {},
	"SaveGLB":              {},
	"SaveGaussianSplat":    {},
	"SavePointCloud":       {},
	"Preview3D":            {},
	"Preview3DAdvanced":    {},
	"PreviewGaussianSplat": {},
}

// PipelineKind 根据工作流的输出节点判断管线类型。识别不出 3D 输出时按图片管线处理，
// 保持与旧行为一致。
func PipelineKind(configJSON []byte) model.PipelineKind {
	var config pipelineConfig
	if err := json.Unmarshal(configJSON, &config); err != nil {
		return model.PipelineKindImage
	}
	value, err := decodeJSON(config.Workflow)
	if err != nil {
		return model.PipelineKindImage
	}
	nodes, ok := value.(map[string]any)
	if !ok {
		return model.PipelineKindImage
	}
	for _, raw := range nodes {
		node, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		classType, _ := node["class_type"].(string)
		if _, delivered := threeDDeliveryNodes[classType]; delivered {
			return model.PipelineKind3D
		}
	}
	return model.PipelineKindImage
}
