// Package httpjob implements the asynchronous, client-owned HTTP job protocol.
// Only configured endpoints receive credentials. The wire protocol uses opaque
// IDs, never executable URLs, including for artifact downloads.
package httpjob

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"regexp"
	"strings"
	"time"

	"mahoujin/contracts/model"
	"mahoujin/contracts/provider"
)

const ID model.Provider = "http-job"
const limit = 512 << 20

var validID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)

type Client struct {
	baseURL, token string
	http           *http.Client
}

func Definition(baseURL, token string) provider.Definition {
	c := &Client{baseURL: baseURL, token: token, http: &http.Client{Timeout: 2 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	return provider.Definition{
		Descriptor: provider.Descriptor{ID: ID, Label: "HTTP Job", Target: provider.Slots,
			Kinds:   []model.PipelineKind{"image", "audio", "3d", "video"},
			Example: json.RawMessage(`{"model":"my-model","parameters":{}}`)},
		Driver: c, ValidateConfig: func(raw json.RawMessage) error {
			var conf struct {
				Model      string                     `json:"model"`
				Parameters map[string]json.RawMessage `json:"parameters"`
			}
			d := json.NewDecoder(bytes.NewReader(raw))
			d.DisallowUnknownFields()
			if err := d.Decode(&conf); err != nil || strings.TrimSpace(conf.Model) == "" {
				return errors.New("http-job 需要 config.model，可选 parameters 对象")
			}
			return nil
		},
	}
}

// Never include server error bodies in user-visible errors or logs.
type statusError int

func (e statusError) Error() string { return fmt.Sprintf("HTTP Job 返回 %d", int(e)) }
func (c *Client) do(ctx context.Context, node model.Node, method, path, key string, body io.Reader, headers map[string]string) (io.ReadCloser, error) {
	if c.baseURL == "" || c.baseURL != node.BaseURL {
		return nil, provider.Safe(errors.New("HTTP Job 上游地址不匹配"))
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, body)
	if err != nil {
		return nil, provider.Safe(err)
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	res, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		res.Body.Close()
		return nil, statusError(res.StatusCode)
	}
	return res.Body, nil
}
func decode(body io.ReadCloser, value any) error {
	defer body.Close()
	b, err := io.ReadAll(io.LimitReader(body, (1<<20)+1))
	if err != nil {
		return err
	}
	if len(b) > 1<<20 || json.Unmarshal(b, value) != nil {
		return errors.New("HTTP Job 响应无效或超过 1 MiB")
	}
	return nil
}
func (c *Client) Check(ctx context.Context, n model.Node) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	body, err := c.do(ctx, n, "GET", "/health", "", nil, nil)
	if err != nil {
		return err
	}
	return body.Close()
}
func (c *Client) Submit(ctx context.Context, n model.Node, p model.Pipeline, input []byte, jobID string) (string, error) {
	payload, err := json.Marshal(map[string]any{"jobId": jobID, "pipeline": p.Name, "revision": p.Revision, "kind": p.Kind, "config": p.Config, "input": json.RawMessage(input)})
	if err != nil {
		return "", provider.Safe(err)
	}
	body, err := c.do(ctx, n, "POST", "/jobs", jobID, bytes.NewReader(payload), map[string]string{"Content-Type": "application/json"})
	if err != nil {
		// Only responses defined as pre-acceptance rejections by the protocol are safe.
		var status statusError
		if errors.As(err, &status) {
			switch status {
			case 400, 401, 403, 404, 413, 422, 429:
				return "", provider.Safe(err)
			}
		}
		return "", err
	}
	var ack struct {
		ID string `json:"id"`
	}
	if err := decode(body, &ack); err != nil {
		return "", err
	}
	if !validID.MatchString(ack.ID) {
		return "", errors.New("HTTP Job 未返回有效任务编号")
	}
	return ack.ID, nil
}
func (c *Client) UploadFile(ctx context.Context, n model.Node, name, mediaType string, data io.Reader) (string, error) {
	body, err := c.do(ctx, n, "POST", "/files", "", data, map[string]string{"X-File-Name": name, "Content-Type": mediaType})
	if err != nil {
		return "", err
	}
	var file struct {
		Reference string `json:"reference"`
	}
	if err := decode(body, &file); err != nil {
		return "", err
	}
	if !validID.MatchString(file.Reference) {
		return "", errors.New("无效的远端文件编号")
	}
	return file.Reference, nil
}

type reply struct {
	Status    string `json:"status"`
	Artifacts []struct {
		ID        string `json:"id"`
		Name      string `json:"name"`
		MediaType string `json:"mediaType"`
	} `json:"artifacts"`
}

func (c *Client) Wait(ctx context.Context, n model.Node, id string) ([]provider.RemoteArtifact, error) {
	if !validID.MatchString(id) {
		return nil, errors.New("无效任务编号")
	}
	for {
		body, err := c.do(ctx, n, "GET", "/jobs/"+id, "", nil, nil)
		if err != nil {
			return nil, err
		}
		var r reply
		if err := decode(body, &r); err != nil {
			return nil, err
		}
		switch r.Status {
		case "succeeded":
			artifacts, err := r.artifacts()
			return artifacts, provider.RemoteStatus(err)
		case "failed", "cancelled":
			return nil, provider.RemoteStatus(fmt.Errorf("远端任务 %s", r.Status))
		case "running", "queued":
		default:
			return nil, errors.New("远端任务状态无效")
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Second):
		}
	}
}
func (r reply) artifacts() ([]provider.RemoteArtifact, error) {
	if len(r.Artifacts) == 0 || len(r.Artifacts) > 64 {
		return nil, errors.New("远端产物数量无效")
	}
	out := make([]provider.RemoteArtifact, 0, len(r.Artifacts))
	seen := map[string]bool{}
	for _, item := range r.Artifacts {
		media, _, err := mime.ParseMediaType(item.MediaType)
		if err != nil || !strings.Contains(media, "/") || !validID.MatchString(item.ID) || seen[item.ID] || item.Name == "" || item.Name == "." || item.Name == ".." || strings.ContainsAny(item.Name, "/\\:\x00\r\n") {
			return nil, errors.New("远端产物描述无效")
		}
		seen[item.ID] = true
		out = append(out, provider.RemoteArtifact{Reference: item.ID, Name: item.Name, MediaType: media})
	}
	return out, nil
}
func (c *Client) Download(ctx context.Context, n model.Node, a provider.RemoteArtifact, w io.Writer) error {
	if !validID.MatchString(a.Reference) {
		return errors.New("无效产物编号")
	}
	body, err := c.do(ctx, n, "GET", "/artifacts/"+a.Reference, "", nil, nil)
	if err != nil {
		return err
	}
	defer body.Close()
	size, err := io.Copy(w, io.LimitReader(body, limit+1))
	if err != nil {
		return err
	}
	if size == 0 || size > limit {
		return errors.New("远端产物为空或超过 512 MiB")
	}
	return nil
}
func (c *Client) Cancel(ctx context.Context, n model.Node, id string) error {
	if !validID.MatchString(id) {
		return errors.New("无效任务编号")
	}
	body, err := c.do(ctx, n, "DELETE", "/jobs/"+id, "", nil, nil)
	if err != nil {
		return err
	}
	var r reply
	if err := decode(body, &r); err != nil {
		return err
	}
	switch r.Status {
	case "cancelled", "failed", "succeeded":
		return nil
	}
	return errors.New("未确认远端任务已停止")
}
