package comfyui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"mahoujin/contracts/model"
	baseprovider "mahoujin/contracts/provider"
)

const maxArtifactBytes int64 = 512 << 20
const maxArtifactsPerJob = 64

type Client struct {
	PartnerKey   string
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
	return &Client{HTTPClient: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, PollInterval: time.Second}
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

func responseError(response *http.Response) *HTTPError {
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
	envelope := map[string]any{"prompt": workflow, "client_id": jobID}
	if c.PartnerKey != "" {
		envelope["extra_data"] = map[string]string{"api_key_comfy_org": c.PartnerKey}
	}
	body, err := json.Marshal(envelope)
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
	var result struct {
		PromptID   string                     `json:"prompt_id"`
		NodeErrors map[string]json.RawMessage `json:"node_errors"`
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		httpErr := responseError(response)
		_ = json.Unmarshal([]byte(httpErr.Body), &result)
		if id := strings.TrimSpace(result.PromptID); id != "" {
			return id, httpErr
		}
		if response.StatusCode >= 400 && response.StatusCode < 500 {
			return "", baseprovider.Safe(httpErr)
		}
		return "", httpErr
	}
	defer response.Body.Close()
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&result); err != nil {
		return strings.TrimSpace(result.PromptID), fmt.Errorf("解析 ComfyUI 提交响应: %w", err)
	}
	result.PromptID = strings.TrimSpace(result.PromptID)
	// 校验失败的输出不影响其他子图入队。返回编号让调度器在提交锁释放后取消；
	// 即使缺少编号，HTTP 200 也不能证明远端未接单。
	if len(result.NodeErrors) > 0 {
		encoded, _ := json.Marshal(result.NodeErrors)
		return result.PromptID, fmt.Errorf("ComfyUI 校验未通过: %s", encoded)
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
		// 原生 3D 输出节点（Save3DAdvanced / SaveGLB / SaveGaussianSplat 等）
		// 通过 comfy_api 的 Saved3DModels 把文件写在 "3d" 字段下。
		Meshes []fileReference `json:"3d"`
		// 音频输出节点（SaveAudio / SaveAudioMP3 / SaveAudioAdvanced 等）
		// 把文件写在 "audio" 字段下。
		Audio []fileReference `json:"audio"`
	} `json:"outputs"`
}

type fileReference struct {
	Filename  string `json:"filename"`
	Subfolder string `json:"subfolder"`
	Type      string `json:"type"`
}

// modelMediaTypes 覆盖 3D 与模型文件；mime.TypeByExtension 在 Windows 上依赖注册表，
// 未必认得这些扩展名。音频输出同理。
var modelMediaTypes = map[string]string{
	".glb":    "model/gltf-binary",
	".gltf":   "model/gltf+json",
	".obj":    "model/obj",
	".stl":    "model/stl",
	".ply":    "model/ply",
	".usdz":   "model/vnd.usdz+zip",
	".fbx":    "application/octet-stream",
	".spz":    "application/octet-stream",
	".splat":  "application/octet-stream",
	".ksplat": "application/octet-stream",
	".wav":    "audio/wav",
	".flac":   "audio/flac",
	".mp3":    "audio/mpeg",
	".ogg":    "audio/ogg",
	".opus":   "audio/opus",
	".m4a":    "audio/mp4",
}

func artifactMediaType(filename string) string {
	extension := strings.ToLower(path.Ext(filename))
	if mediaType, ok := modelMediaTypes[extension]; ok {
		return mediaType
	}
	if mediaType := mime.TypeByExtension(extension); mediaType != "" {
		return mediaType
	}
	return "application/octet-stream"
}

func (c *Client) Wait(ctx context.Context, node model.Node, remoteJobID string) ([]baseprovider.RemoteArtifact, error) {
	jobID, report := baseprovider.ProgressObserver(ctx)
	var latest atomic.Pointer[baseprovider.Progress]
	ticker := time.NewTicker(c.pollInterval())
	defer ticker.Stop()
	consecutiveFailures := 0
	emptyReads := 0
	for {
		if p := latest.Swap(nil); p != nil {
			report(*p)
		}
		artifacts, done, err := c.readHistory(ctx, node, remoteJobID)
		if done {
			if err != nil {
				return nil, err
			}
			if len(artifacts) == 0 {
				return nil, baseprovider.RemoteStatus(fmt.Errorf("ComfyUI 任务完成但没有图片、3D 或音频产物"))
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
			// A cached or recovered job may already be complete on the first read.
			if emptyReads == 1 && report != nil && jobID != "" {
				watchCtx, cancel := context.WithCancel(ctx)
				defer cancel()
				go c.watchProgress(watchCtx, node, jobID, remoteJobID, &latest)
			}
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
		files := append(append(append(append([]fileReference{}, output.Images...), output.GIFs...), output.Meshes...), output.Audio...)
		for _, file := range files {
			if file.Filename == "" {
				continue
			}
			reference, _ := json.Marshal(file)
			mediaType := artifactMediaType(file.Filename)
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
	return strings.TrimSpace(id)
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
	// Missing lists or unreadable IDs are not evidence that the target left.
	if state.Running == nil || state.Pending == nil || containsPrompt(state.Running, "") || containsPrompt(state.Pending, "") {
		return state, fmt.Errorf("ComfyUI 队列缺少运行列表、等待列表或任务编号")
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
			// registered instances must be dedicated to this server.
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

// UploadFile 把任务输入文件送进 ComfyUI 的 input 目录，返回 LoadImage 可用的文件名。
func (c *Client) UploadFile(ctx context.Context, node model.Node, name, _ string, data io.Reader) (string, error) {
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	fileName := path.Base(strings.TrimSpace(name))
	if fileName == "" || fileName == "." {
		fileName = "input.bin"
	}
	part, err := form.CreateFormFile("image", fileName)
	if err != nil {
		return "", baseprovider.Safe(err)
	}
	if _, err := io.Copy(part, data); err != nil {
		return "", baseprovider.Safe(fmt.Errorf("读取上传文件: %w", err))
	}
	if err := form.WriteField("overwrite", "true"); err != nil {
		return "", baseprovider.Safe(err)
	}
	if err := form.WriteField("type", "input"); err != nil {
		return "", baseprovider.Safe(err)
	}
	if err := form.Close(); err != nil {
		return "", baseprovider.Safe(err)
	}

	uploadContext, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(uploadContext, http.MethodPost, endpoint(node, "/upload/image"), &body)
	if err != nil {
		return "", baseprovider.Safe(err)
	}
	request.Header.Set("Content-Type", form.FormDataContentType())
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
		Name      string `json:"name"`
		Subfolder string `json:"subfolder"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&result); err != nil {
		return "", fmt.Errorf("解析 ComfyUI 上传响应: %w", err)
	}
	if result.Name == "" {
		return "", fmt.Errorf("ComfyUI 上传响应缺少 name")
	}
	if result.Subfolder != "" {
		return path.Join(result.Subfolder, result.Name), nil
	}
	return result.Name, nil
}
