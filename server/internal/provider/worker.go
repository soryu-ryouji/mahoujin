package provider

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	wire "mahoujin/contracts/provider"
	"mahoujin/server/internal/model"
)

// WorkerPathPrefix is the client worker route. Node base URLs point here, so the
// server authenticates those requests with the shared client token while
// leaving direct (test or legacy) endpoints untouched.
const WorkerPathPrefix = wire.Prefix

type workerAuthTransport struct {
	base  http.RoundTripper
	token string
}

func (t workerAuthTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	if t.token == "" || !strings.HasPrefix(request.URL.Path, WorkerPathPrefix) || request.Header.Get("Authorization") != "" {
		return t.base.RoundTrip(request)
	}
	clone := request.Clone(request.Context())
	clone.Header.Set("Authorization", "Bearer "+t.token)
	return t.base.RoundTrip(clone)
}

// NewWorkerHTTPClient returns the HTTP client providers must use for client-owned
// resources. It never sends the client token anywhere except worker paths.
func NewWorkerHTTPClient(clientToken string) *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	return &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }, Transport: workerAuthTransport{base: transport, token: clientToken}}
}

// Remote implements the scheduler interface solely in terms of Client RPCs.
// Network failures after submission are ambiguous, never safe to resubmit.
type Remote struct{ http *http.Client }

type jobIDKey struct{}

// WithJobID propagates the scheduler ID for correlation, including after
// restart. Only the upstream ID is used to operate on the remote job.
func WithJobID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, jobIDKey{}, id)
}

func (c *Remote) call(ctx context.Context, n model.Node, op string, in Request, data io.Reader, media string, dest io.Writer) (Response, error) {
	var out Response
	if n.ClientID == "" || n.Binding == "" {
		return out, Safe(errors.New("缺少 Client 资源绑定"))
	}
	if in.JobID == "" {
		in.JobID, _ = ctx.Value(jobIDKey{}).(string)
	}
	if data == nil {
		raw, err := json.Marshal(in)
		if err != nil {
			return out, Safe(err)
		}
		data = bytes.NewReader(raw)
		media = "application/json"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, n.BaseURL+"/"+op, data)
	if err != nil {
		return out, Safe(err)
	}
	req.Header.Set("Content-Type", media)
	req.Header.Set(wire.BindingHeader, n.Binding)
	_, report := wire.ProgressObserver(ctx)
	if op == "wait" && report != nil {
		req.Header.Set("Accept", wire.WaitStream)
	}
	if in.JobID != "" && strings.HasPrefix(op, "upload?") {
		req.Header.Set(wire.JobHeader, in.JobID)
	}
	res, err := c.http.Do(req)
	if err != nil {
		return out, err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return out, fmt.Errorf("Client %s 操作 %s 返回 %d", n.ClientID, op, res.StatusCode)
	}
	// Older Clients ignore Accept and still return the original single response.
	if op == "wait" && res.Header.Get("Content-Type") == wire.WaitStream {
		return readWaitStream(res.Body, report)
	}
	if dest != nil {
		size, err := io.Copy(dest, io.LimitReader(res.Body, (512<<20)+1))
		if err != nil {
			return out, err
		}
		if size > 512<<20 || res.Trailer.Get("X-Mahoujin-Complete") != "1" {
			return out, errors.New("Client 产物超限或下载不完整")
		}
		return out, nil
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, (64<<20)+1))
	if err != nil {
		return out, err
	}
	if len(raw) > 64<<20 || json.Unmarshal(raw, &out) != nil {
		return out, errors.New("Client 响应过大或无效")
	}
	return out, out.Err()
}

func readWaitStream(body io.Reader, report func(wire.Progress)) (Response, error) {
	scanner := bufio.NewScanner(body)
	scanner.Buffer(nil, (64<<20)+1)
	for scanner.Scan() {
		var event wire.WaitEvent
		if json.Unmarshal(scanner.Bytes(), &event) != nil || (event.Result == nil) == (event.Progress == nil) {
			return Response{}, errors.New("Client 等待响应无效")
		}
		if event.Result != nil {
			return *event.Result, event.Result.Err()
		}
		if report != nil && event.Progress.Valid() {
			report(*event.Progress)
		}
	}
	if err := scanner.Err(); err != nil {
		return Response{}, err
	}
	return Response{}, errors.New("Client 等待连接中断，未收到最终结果")
}

func (c *Remote) rpc(ctx context.Context, n model.Node, op string, in Request) (Response, error) {
	if op != "wait" {
		timeout := 45 * time.Second
		if op == "check" {
			timeout = 8 * time.Second
		}
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	return c.call(ctx, n, op, in, nil, "", nil)
}

func (c *Remote) Check(ctx context.Context, n model.Node) error {
	_, err := c.rpc(ctx, n, "check", Request{})
	return err
}

func (c *Remote) Submit(ctx context.Context, n model.Node, p model.Pipeline, input []byte, id string) (string, error) {
	res, err := c.rpc(ctx, n, "submit", Request{Pipeline: &p, Input: input, JobID: id})
	if err == nil && res.RemoteID == "" {
		err = errors.New("Client 未确认任务编号")
	}
	return res.RemoteID, err
}

func (c *Remote) Wait(ctx context.Context, n model.Node, id string) ([]RemoteArtifact, error) {
	res, err := c.rpc(ctx, n, "wait", Request{RemoteID: id})
	return res.Artifacts, err
}

func (c *Remote) Cancel(ctx context.Context, n model.Node, id string) error {
	_, err := c.rpc(ctx, n, "cancel", Request{RemoteID: id})
	return err
}

func (c *Remote) Download(ctx context.Context, n model.Node, a RemoteArtifact, w io.Writer) error {
	_, err := c.call(ctx, n, "download", Request{Artifact: &a}, nil, "", w)
	return err
}

func (c *Remote) UploadFile(ctx context.Context, n model.Node, name, media string, data io.Reader) (string, error) {
	if !n.Capability.FileUpload {
		return "", Safe(errors.New("Client 未开放文件上传"))
	}
	res, err := c.call(ctx, n, "upload?name="+url.QueryEscape(name), Request{}, data, media, nil)
	return res.FileName, err
}
