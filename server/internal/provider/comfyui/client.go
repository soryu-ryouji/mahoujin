package comfyui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync"
	"syscall"
	"time"

	"mahoujin/server/internal/model"
	baseprovider "mahoujin/server/internal/provider"
)

const maxArtifactBytes int64 = 512 << 20
const maxArtifactsPerJob = 64

type Client struct {
	HTTPClient   *http.Client
	PollInterval time.Duration
	operationMu  sync.Mutex
	operations   map[string]*sync.Mutex
}

func (c *Client) lockOperation(node model.Node) func() {
	key := strings.TrimRight(node.BaseURL, "/")
	c.operationMu.Lock()
	if c.operations == nil {
		c.operations = make(map[string]*sync.Mutex)
	}
	lock := c.operations[key]
	if lock == nil {
		lock = &sync.Mutex{}
		c.operations[key] = lock
	}
	c.operationMu.Unlock()
	lock.Lock()
	return lock.Unlock
}

func NewClient() *Client {
	return &Client{HTTPClient: &http.Client{}, PollInterval: time.Second}
}

func (c *Client) httpClient() *http.Client {
	if c.HTTPClient == nil {
		return http.DefaultClient
	}
	return c.HTTPClient
}

func (c *Client) pollInterval() time.Duration {
	if c.PollInterval <= 0 {
		return time.Second
	}
	return c.PollInterval
}

func endpoint(node model.Node, route string) string {
	return strings.TrimRight(node.BaseURL, "/") + route
}

type HTTPError struct {
	StatusCode int
	Status     string
	Body       string
}

func (e *HTTPError) Error() string {
	return fmt.Sprintf("ComfyUI HTTP %s: %s", e.Status, e.Body)
}

func responseError(response *http.Response) error {
	defer response.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(response.Body, 8192))
	message := strings.TrimSpace(string(body))
	if message == "" {
		message = response.Status
	}
	return &HTTPError{StatusCode: response.StatusCode, Status: response.Status, Body: message}
}

func (c *Client) Check(ctx context.Context, node model.Node) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint(node, "/system_stats"), nil)
	if err != nil {
		return err
	}
	response, err := c.httpClient().Do(request)
	if err != nil {
		return err
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return responseError(response)
	}
	defer response.Body.Close()
	_, err = io.Copy(io.Discard, io.LimitReader(response.Body, 1<<20))
	return err
}

func (c *Client) Submit(ctx context.Context, node model.Node, pipeline model.Pipeline, input []byte, jobID string) (string, error) {
	unlock := c.lockOperation(node)
	defer unlock()
	workflow, err := ExpandWorkflow(pipeline.Config, input)
	if err != nil {
		return "", baseprovider.Safe(err)
	}
	body, err := json.Marshal(map[string]any{"prompt": workflow, "client_id": jobID})
	if err != nil {
		return "", baseprovider.Safe(err)
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint(node, "/prompt"), bytes.NewReader(body))
	if err != nil {
		return "", baseprovider.Safe(err)
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := c.httpClient().Do(request)
	if err != nil {
		if errors.Is(err, syscall.ECONNREFUSED) {
			return "", baseprovider.Retryable(err)
		}
		return "", err
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		if response.StatusCode >= 400 && response.StatusCode < 500 {
			return "", baseprovider.Safe(responseError(response))
		}
		return "", responseError(response)
	}
	defer response.Body.Close()
	var result struct {
		PromptID string `json:"prompt_id"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&result); err != nil {
		return "", fmt.Errorf("解析 ComfyUI 提交响应: %w", err)
	}
	if result.PromptID == "" {
		return "", fmt.Errorf("ComfyUI 提交响应缺少 prompt_id")
	}
	return result.PromptID, nil
}

type historyEntry struct {
	Status struct {
		StatusStr string `json:"status_str"`
		Completed bool   `json:"completed"`
		Messages  []any  `json:"messages"`
	} `json:"status"`
	Outputs map[string]struct {
		Images []fileReference `json:"images"`
		GIFs   []fileReference `json:"gifs"`
	} `json:"outputs"`
}

type fileReference struct {
	Filename  string `json:"filename"`
	Subfolder string `json:"subfolder"`
	Type      string `json:"type"`
}

func (c *Client) Wait(ctx context.Context, node model.Node, remoteJobID string) ([]baseprovider.RemoteArtifact, error) {
	ticker := time.NewTicker(c.pollInterval())
	defer ticker.Stop()
	consecutiveFailures := 0
	emptyReads := 0
	for {
		artifacts, done, err := c.readHistory(ctx, node, remoteJobID)
		if done {
			if err != nil {
				return nil, err
			}
			if len(artifacts) == 0 {
				return nil, baseprovider.RemoteStatus(fmt.Errorf("ComfyUI 任务完成但没有图片产物"))
			}
			return artifacts, nil
		}
		if err != nil {
			if !temporaryHistoryError(err) {
				return nil, err
			}
			consecutiveFailures++
			if consecutiveFailures >= 5 {
				return nil, fmt.Errorf("ComfyUI 历史接口连续失败 %d 次: %w", consecutiveFailures, err)
			}
		} else {
			consecutiveFailures = 0
			emptyReads++
			if emptyReads%3 == 0 {
				state, queueErr := c.queue(ctx, node)
				if queueErr != nil {
					if !temporaryHistoryError(queueErr) {
						return nil, queueErr
					}
				} else if !containsPrompt(state.Running, remoteJobID) && !containsPrompt(state.Pending, remoteJobID) {
					return nil, baseprovider.RemoteStatus(fmt.Errorf("ComfyUI 历史中没有结果，且远端任务已不在队列"))
				}
			}
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-ticker.C:
		}
	}
}

func temporaryHistoryError(err error) bool {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	var httpErr *HTTPError
	if errors.As(err, &httpErr) {
		return httpErr.StatusCode >= 500
	}
	var networkError net.Error
	return errors.As(err, &networkError)
}

func (c *Client) readHistory(ctx context.Context, node model.Node, remoteJobID string) ([]baseprovider.RemoteArtifact, bool, error) {
	requestContext, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(requestContext, http.MethodGet, endpoint(node, "/history/"+url.PathEscape(remoteJobID)), nil)
	if err != nil {
		return nil, false, err
	}
	response, err := c.httpClient().Do(request)
	if err != nil {
		return nil, false, err
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, false, responseError(response)
	}
	defer response.Body.Close()
	var history map[string]historyEntry
	if err := json.NewDecoder(io.LimitReader(response.Body, 16<<20)).Decode(&history); err != nil {
		return nil, false, err
	}
	entry, ok := history[remoteJobID]
	if !ok {
		return nil, false, nil
	}
	if entry.Status.StatusStr == "error" {
		message, _ := json.Marshal(entry.Status.Messages)
		return nil, true, baseprovider.RemoteStatus(fmt.Errorf("ComfyUI 执行失败: %s", string(message)))
	}
	if !entry.Status.Completed {
		return nil, false, nil
	}
	artifacts := []baseprovider.RemoteArtifact{}
	for _, output := range entry.Outputs {
		files := append(append([]fileReference{}, output.Images...), output.GIFs...)
		for _, file := range files {
			if file.Filename == "" {
				continue
			}
			reference, _ := json.Marshal(file)
			mediaType := mime.TypeByExtension(strings.ToLower(path.Ext(file.Filename)))
			if mediaType == "" {
				mediaType = "application/octet-stream"
			}
			artifacts = append(artifacts, baseprovider.RemoteArtifact{
				Name: path.Base(file.Filename), MediaType: mediaType, Reference: string(reference),
			})
			if len(artifacts) > maxArtifactsPerJob {
				return nil, false, fmt.Errorf("ComfyUI 产物数量超过 %d", maxArtifactsPerJob)
			}
		}
	}
	return artifacts, true, nil
}

func (c *Client) Download(ctx context.Context, node model.Node, artifact baseprovider.RemoteArtifact, destination io.Writer) error {
	var file fileReference
	if err := json.Unmarshal([]byte(artifact.Reference), &file); err != nil {
		return fmt.Errorf("解析 ComfyUI 产物引用: %w", err)
	}
	query := url.Values{"filename": {file.Filename}, "subfolder": {file.Subfolder}, "type": {file.Type}}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint(node, "/view?"+query.Encode()), nil)
	if err != nil {
		return err
	}
	response, err := c.httpClient().Do(request)
	if err != nil {
		return err
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return responseError(response)
	}
	defer response.Body.Close()
	if response.ContentLength > maxArtifactBytes {
		return fmt.Errorf("ComfyUI 产物超过 %d 字节上限", maxArtifactBytes)
	}
	written, err := io.Copy(destination, io.LimitReader(response.Body, maxArtifactBytes+1))
	if err != nil {
		return fmt.Errorf("下载 ComfyUI 产物: %w", err)
	}
	if written > maxArtifactBytes {
		return fmt.Errorf("ComfyUI 产物超过 %d 字节上限", maxArtifactBytes)
	}
	return nil
}

type queueState struct {
	Running []queueItem `json:"queue_running"`
	Pending []queueItem `json:"queue_pending"`
}

type queueItem []json.RawMessage

func (item queueItem) promptID() string {
	if len(item) < 2 {
		return ""
	}
	var id string
	_ = json.Unmarshal(item[1], &id)
	return id
}

func (c *Client) queue(ctx context.Context, node model.Node) (queueState, error) {
	var state queueState
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint(node, "/queue"), nil)
	if err != nil {
		return state, err
	}
	response, err := c.httpClient().Do(request)
	if err != nil {
		return state, err
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return state, responseError(response)
	}
	defer response.Body.Close()
	if err := json.NewDecoder(io.LimitReader(response.Body, 16<<20)).Decode(&state); err != nil {
		return state, fmt.Errorf("解析 ComfyUI 队列: %w", err)
	}
	return state, nil
}

func containsPrompt(items []queueItem, remoteJobID string) bool {
	for _, item := range items {
		if item.promptID() == remoteJobID {
			return true
		}
	}
	return false
}

func (c *Client) postCancellation(ctx context.Context, node model.Node, route string, body []byte) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint(node, route), bytes.NewReader(body))
	if err != nil {
		return err
	}
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := c.httpClient().Do(request)
	if err != nil {
		return err
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return responseError(response)
	}
	response.Body.Close()
	return nil
}

func (c *Client) Cancel(ctx context.Context, node model.Node, remoteJobID string) error {
	unlock := c.lockOperation(node)
	defer unlock()
	interrupted := false
	for {
		state, err := c.queue(ctx, node)
		if err != nil {
			return err
		}
		running := containsPrompt(state.Running, remoteJobID)
		pending := containsPrompt(state.Pending, remoteJobID)
		if !running && !pending {
			return nil
		}
		if pending {
			body, _ := json.Marshal(map[string]any{"delete": []string{remoteJobID}})
			if err := c.postCancellation(ctx, node, "/queue", body); err != nil {
				return err
			}
		} else if running && !interrupted {
			// ComfyUI only exposes instance-wide interruption. Check the target first;
			// registered instances must be dedicated to this controller.
			if err := c.postCancellation(ctx, node, "/interrupt", nil); err != nil {
				return err
			}
			interrupted = true
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}
