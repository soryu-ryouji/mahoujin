package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"mahoujin/server/internal/model"
)

// YuE2 adapts the HTTP API exposed by YuE2 Studio's yue-server.
type YuE2 struct {
	HTTPClient *http.Client
}

// NewYuE2 returns a YuE2 provider that authenticates agent requests with the
// shared client token.
func NewYuE2(clientToken string) YuE2 {
	return YuE2{HTTPClient: NewAgentHTTPClient(clientToken)}
}

func (y YuE2) client() *http.Client {
	if y.HTTPClient != nil {
		return y.HTTPClient
	}
	return http.DefaultClient
}

func yueEndpoint(node model.Node, route string) string {
	return strings.TrimRight(node.BaseURL, "/") + route
}

func (y YuE2) Check(ctx context.Context, node model.Node) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	response, err := y.get(ctx, yueEndpoint(node, "/health"))
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return yueResponseError(response)
	}
	_, _ = io.Copy(io.Discard, response.Body)
	return nil
}

func (y YuE2) Submit(ctx context.Context, node model.Node, pipeline model.Pipeline, input []byte, _ string) (string, error) {
	requestBody, err := mergeYuERequest(pipeline.Config, input)
	if err != nil {
		return "", Safe(err)
	}
	body, err := json.Marshal(requestBody)
	if err != nil {
		return "", Safe(err)
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, yueEndpoint(node, "/synth"), bytes.NewReader(body))
	if err != nil {
		return "", Safe(err)
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := y.client().Do(request)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return "", err
		}
		return "", Retryable(err)
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		if response.StatusCode >= 400 && response.StatusCode < 500 {
			return "", Safe(yueResponseError(response))
		}
		return "", yueResponseError(response)
	}
	defer response.Body.Close()
	var result struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&result); err != nil {
		return "", fmt.Errorf("解析 YuE2 提交响应: %w", err)
	}
	if strings.TrimSpace(result.ID) == "" {
		return "", fmt.Errorf("YuE2 提交响应缺少 id")
	}
	return result.ID, nil
}

func (y YuE2) Wait(ctx context.Context, node model.Node, remoteJobID string) ([]RemoteArtifact, error) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	retryDeadline := time.Now().Add(30 * time.Second)
	for {
		status, err := y.jobStatus(ctx, node, remoteJobID)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if time.Now().After(retryDeadline) {
				return nil, err
			}
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-ticker.C:
			}
			continue
		}
		retryDeadline = time.Now().Add(30 * time.Second)
		switch strings.ToLower(strings.TrimSpace(status.Status)) {
		case "done":
			return y.resultArtifacts(ctx, node, remoteJobID)
		case "failed":
			message := strings.TrimSpace(status.Error)
			if message == "" {
				message = "YuE2 生成失败"
			}
			return nil, RemoteStatus(errors.New(message))
		case "cancelled":
			return nil, RemoteStatus(errors.New("YuE2 任务已取消"))
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-ticker.C:
		}
	}
}

func (y YuE2) Download(ctx context.Context, node model.Node, artifact RemoteArtifact, destination io.Writer) error {
	remoteJobID, index, err := parseYuEReference(artifact.Reference)
	if err != nil {
		return err
	}
	found := false
	err = y.walkResult(ctx, node, remoteJobID, func(audioIndex int, _ string, reader io.Reader) error {
		if audioIndex != index {
			_, _ = io.Copy(io.Discard, reader)
			return nil
		}
		found = true
		_, err := io.Copy(destination, reader)
		return err
	})
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("YuE2 结果里找不到第 %d 个音频", index)
	}
	return nil
}

func (y YuE2) Cancel(ctx context.Context, node model.Node, remoteJobID string) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost,
		yueEndpoint(node, "/job?id="+url.QueryEscape(remoteJobID)+"&cancel=1"), nil)
	if err != nil {
		return err
	}
	response, err := y.client().Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusNotFound {
		return nil
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return yueResponseError(response)
	}
	_, _ = io.Copy(io.Discard, response.Body)
	return nil
}

type yueJobStatus struct {
	Status string `json:"status"`
	Error  string `json:"error"`
}

func (y YuE2) jobStatus(ctx context.Context, node model.Node, remoteJobID string) (yueJobStatus, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	response, err := y.get(ctx, yueEndpoint(node, "/job?id="+url.QueryEscape(remoteJobID)))
	if err != nil {
		return yueJobStatus{}, err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return yueJobStatus{}, yueResponseError(response)
	}
	var status yueJobStatus
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&status); err != nil {
		return yueJobStatus{}, fmt.Errorf("解析 YuE2 状态: %w", err)
	}
	return status, nil
}

func (y YuE2) resultArtifacts(ctx context.Context, node model.Node, remoteJobID string) ([]RemoteArtifact, error) {
	type audioPart struct {
		mediaType string
		index     int
	}
	parts := []audioPart{}
	err := y.walkResult(ctx, node, remoteJobID, func(index int, mediaType string, reader io.Reader) error {
		parts = append(parts, audioPart{mediaType: mediaType, index: index})
		_, err := io.Copy(io.Discard, reader)
		return err
	})
	if err != nil {
		return nil, err
	}
	if len(parts) == 0 {
		return nil, RemoteStatus(errors.New("YuE2 任务完成但没有音频产物"))
	}
	artifacts := make([]RemoteArtifact, 0, len(parts))
	for _, part := range parts {
		extension := audioExtension(part.mediaType)
		name := fmt.Sprintf("yue2-%s.%s", remoteJobID, extension)
		if len(parts) > 1 {
			name = fmt.Sprintf("yue2-%s-%02d.%s", remoteJobID, part.index+1, extension)
		}
		artifacts = append(artifacts, RemoteArtifact{
			Name: name, MediaType: part.mediaType,
			Reference: remoteJobID + "|" + strconv.Itoa(part.index),
		})
	}
	return artifacts, nil
}

func (y YuE2) walkResult(ctx context.Context, node model.Node, remoteJobID string, visit func(index int, mediaType string, reader io.Reader) error) error {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	response, err := y.get(ctx, yueEndpoint(node, "/job?id="+url.QueryEscape(remoteJobID)+"&result=1"))
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return yueResponseError(response)
	}
	mediaType, params, err := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if err != nil || !strings.HasPrefix(strings.ToLower(mediaType), "multipart/") || params["boundary"] == "" {
		return fmt.Errorf("YuE2 结果不是 multipart 响应: %s", response.Header.Get("Content-Type"))
	}
	reader := multipart.NewReader(response.Body, params["boundary"])
	audioIndex := 0
	for {
		part, err := reader.NextPart()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("读取 YuE2 结果: %w", err)
		}
		partType, _, _ := mime.ParseMediaType(part.Header.Get("Content-Type"))
		if strings.HasPrefix(strings.ToLower(partType), "audio/") {
			index := audioIndex
			audioIndex++
			if err := visit(index, partType, part); err != nil {
				part.Close()
				return err
			}
		} else {
			_, _ = io.Copy(io.Discard, part)
		}
		part.Close()
	}
}

func (y YuE2) get(ctx context.Context, url string) (*http.Response, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	return y.client().Do(request)
}

func mergeYuERequest(config, input []byte) (map[string]any, error) {
	merged := map[string]any{}
	if len(bytes.TrimSpace(config)) > 0 {
		if err := decodeJSONObject(config, &merged); err != nil {
			return nil, fmt.Errorf("pipeline config 必须是 JSON 对象: %w", err)
		}
	}
	if len(bytes.TrimSpace(input)) > 0 {
		override := map[string]any{}
		if err := decodeJSONObject(input, &override); err != nil {
			return nil, fmt.Errorf("job input 必须是 JSON 对象: %w", err)
		}
		merged = deepMerge(merged, override)
	}
	format, _ := merged["output_format"].(string)
	if strings.TrimSpace(format) == "" {
		merged["output_format"] = "mp3"
	}
	// title 只是 Mahoujin 的展示名和下载文件名，YuE2 的 /synth 不接受该字段。
	delete(merged, "title")
	return merged, nil
}

func decodeJSONObject(data []byte, destination *map[string]any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	return decoder.Decode(destination)
}

func deepMerge(base, override map[string]any) map[string]any {
	result := make(map[string]any, len(base)+len(override))
	for key, value := range base {
		result[key] = value
	}
	for key, value := range override {
		if nestedOverride, ok := value.(map[string]any); ok {
			if nestedBase, ok := result[key].(map[string]any); ok {
				result[key] = deepMerge(nestedBase, nestedOverride)
				continue
			}
		}
		result[key] = value
	}
	return result
}

func parseYuEReference(reference string) (string, int, error) {
	parts := strings.SplitN(reference, "|", 2)
	if len(parts) != 2 || parts[0] == "" {
		return "", 0, fmt.Errorf("无效的 YuE2 产物引用: %q", reference)
	}
	index, err := strconv.Atoi(parts[1])
	if err != nil || index < 0 {
		return "", 0, fmt.Errorf("无效的 YuE2 音频序号: %q", reference)
	}
	return parts[0], index, nil
}

func audioExtension(mediaType string) string {
	switch strings.ToLower(strings.TrimSpace(mediaType)) {
	case "audio/mpeg", "audio/mp3":
		return "mp3"
	case "audio/wav", "audio/wave", "audio/x-wav":
		return "wav"
	case "audio/flac", "audio/x-flac":
		return "flac"
	case "audio/ogg":
		return "ogg"
	case "audio/mp4", "audio/x-m4a":
		return "m4a"
	default:
		return "bin"
	}
}

type yueHTTPError struct {
	StatusCode int
	Status     string
	Body       string
}

func (e *yueHTTPError) Error() string {
	return fmt.Sprintf("YuE2 HTTP %s: %s", e.Status, e.Body)
}

func yueResponseError(response *http.Response) error {
	defer response.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(response.Body, 8192))
	message := strings.TrimSpace(string(body))
	if message == "" {
		message = response.Status
	}
	return &yueHTTPError{StatusCode: response.StatusCode, Status: response.Status, Body: message}
}
