package scheduler

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"mahoujin/server/internal/jobfiles"
	"mahoujin/server/internal/model"
	"mahoujin/server/internal/provider"
)

// submitJob 先在本机把输入文件上传到目标节点，再提交工作流。
func (s *Scheduler) submitJob(ctx context.Context, implementation provider.Provider, node model.Node, pipeline model.Pipeline, job model.Job) (string, error) {
	input, err := s.prepareInput(ctx, implementation, node, job.Input, job.ID)
	if err != nil {
		return "", err
	}
	return implementation.Submit(ctx, node, pipeline, input, job.ID)
}

// prepareInput 把 input 里的 file:<id> 引用上传到目标节点，并替换成远端文件名。
// 没有文件引用时原样返回，避免不必要地重新编码 JSON（seed 等数字要保持原样）。
func (s *Scheduler) prepareInput(ctx context.Context, implementation provider.Provider, node model.Node, input []byte, jobID string) ([]byte, error) {
	if !bytes.Contains(input, []byte(`"file:`)) {
		return input, nil
	}
	uploader, ok := implementation.(provider.FileUploader)
	if !ok {
		return nil, provider.Safe(fmt.Errorf("当前 Provider 不支持任务输入文件"))
	}

	var value any
	decoder := json.NewDecoder(bytes.NewReader(input))
	decoder.UseNumber()
	if err := decoder.Decode(&value); err != nil {
		return nil, provider.Safe(fmt.Errorf("解析任务 input: %w", err))
	}

	uploaded := map[string]string{}
	index := 0
	var walk func(any) (any, error)
	walk = func(current any) (any, error) {
		switch typed := current.(type) {
		case map[string]any:
			for key, child := range typed {
				replaced, err := walk(child)
				if err != nil {
					return nil, err
				}
				typed[key] = replaced
			}
			return typed, nil
		case []any:
			for position, child := range typed {
				replaced, err := walk(child)
				if err != nil {
					return nil, err
				}
				typed[position] = replaced
			}
			return typed, nil
		case string:
			id, ok := strings.CutPrefix(typed, "file:")
			if !ok {
				return typed, nil
			}
			if name, done := uploaded[id]; done {
				return name, nil
			}
			file, data, err := jobfiles.Open(s.dataDir, id)
			if err != nil {
				return nil, provider.Safe(fmt.Errorf("读取输入文件 %s: %w", id, err))
			}
			index++
			remoteName := fmt.Sprintf("mj_%s_%d%s", jobID, index, jobfiles.Extension(file.Name, file.MediaType))
			name, err := uploader.UploadFile(ctx, node, remoteName, file.MediaType, bytes.NewReader(data))
			if err != nil {
				if provider.IsSafe(err) || provider.IsRetryable(err) {
					return nil, err
				}
				return nil, provider.Safe(err)
			}
			uploaded[id] = name
			return name, nil
		}
		return current, nil
	}

	replaced, err := walk(value)
	if err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(replaced)
	if err != nil {
		return nil, provider.Safe(fmt.Errorf("编码任务 input: %w", err))
	}
	return encoded, nil
}
