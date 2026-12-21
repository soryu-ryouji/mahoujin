// Package worker exposes a fixed set of authenticated execution operations.
package worker

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"mahoujin/contracts/model"
	"mahoujin/contracts/provider"
)

type Worker struct {
	logger    *slog.Logger
	token     string
	resources []model.ClientResource
	byID      map[string]*binding
}

type binding struct {
	public    model.ClientResource
	local     model.Node
	driver    provider.Definition
	secret    string
	mu        sync.RWMutex
	workflows map[string]string
}

func New(client, host, token string, resources []Resource) (*Worker, error) {
	if token == "" {
		return nil, errors.New("缺少 client token")
	}
	w := &Worker{logger: slog.Default(), token: token, byID: map[string]*binding{}}
	for _, r := range resources {
		if r.ID == "" || w.byID[r.ID] != nil {
			return nil, fmt.Errorf("资源 id 为空或重复: %s", r.ID)
		}
		b, err := bind(client, host, r)
		if err != nil {
			return nil, fmt.Errorf("资源 %s: %w", r.ID, err)
		}
		w.byID[r.ID] = b
		w.resources = append(w.resources, b.public)
	}
	return w, nil
}

// Resources returns a detached heartbeat snapshot. Modifying it cannot
// change the allowlist enforced by running handlers.
func (w *Worker) Resources() []model.ClientResource {
	result := slices.Clone(w.resources)
	for i := range result {
		result[i].Pipelines = slices.Clone(result[i].Pipelines)
		result[i].Capability.Kinds = slices.Clone(result[i].Capability.Kinds)
		result[i].Capability.Example = slices.Clone(result[i].Capability.Example)
	}
	return result
}

func (w *Worker) ServeHTTP(out http.ResponseWriter, r *http.Request) {
	if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+w.token)) != 1 {
		http.Error(out, "unauthorized", 401)
		return
	}
	id, op, ok := strings.Cut(strings.TrimPrefix(r.URL.Path, provider.Prefix), "/")
	b := w.byID[id]
	if !strings.HasPrefix(r.URL.Path, provider.Prefix) || !ok || r.Method != "POST" || b == nil || !b.public.Enabled || strings.Contains(op, "/") {
		http.NotFound(out, r)
		return
	}
	if r.Header.Get(provider.BindingHeader) != b.public.Binding {
		http.Error(out, "resource changed", 409)
		return
	}
	r.Body = http.MaxBytesReader(out, r.Body, 32<<20)
	var in provider.Request
	var result provider.Response
	if op != "upload" {
		dec := json.NewDecoder(r.Body)
		dec.DisallowUnknownFields()
		if dec.Decode(&in) != nil || dec.Decode(&struct{}{}) != io.EOF {
			http.Error(out, "invalid request", 400)
			return
		}
	}
	if op == "upload" {
		in.JobID = r.Header.Get(provider.JobHeader)
	}
	start := time.Now()
	if op == "download" {
		if in.Artifact == nil {
			http.Error(out, "missing artifact", 400)
			return
		}
		out.Header().Set("Content-Type", "application/octet-stream")
		out.Header().Set("Trailer", "X-Mahoujin-Complete")
		err := b.driver.Driver.Download(r.Context(), b.local, *in.Artifact, out)
		w.logOperation(r.Context(), b, op, in, result, start, err)
		if err != nil {
			return
		}
		// Force headers before setting the trailer, including empty artifacts.
		_, _ = out.Write(nil)
		out.Header().Set("X-Mahoujin-Complete", "1")
		return
	}
	err := b.execute(r, op, in, &result)
	w.logOperation(r.Context(), b, op, in, result, start, err)
	if err != nil {
		result.Code = provider.ErrorCode(err)
		result.Error = b.redact(err.Error())
	}
	out.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(out).Encode(result)
}

func (b *binding) redact(message string) string {
	if b.secret != "" {
		message = strings.ReplaceAll(message, b.secret, "[redacted]")
	}
	return strings.ReplaceAll(message, b.local.BaseURL, "[upstream]")
}

var fileName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,95}\.json$`)

func (b *binding) execute(r *http.Request, op string, in provider.Request, res *provider.Response) error {
	ctx, n, d, cap := r.Context(), b.local, b.driver.Driver, b.public.Capability
	var err error
	switch op {
	case "check":
		return d.Check(ctx, n)
	case "discover":
		if !cap.Discovery {
			break
		}
		res.Discovery, err = b.discover(ctx)
		return err
	case "workflow":
		if !cap.WorkflowWrite || !fileName.MatchString(in.FileName) || len(in.Workflow) > 4<<20 {
			break
		}
		writer := d.(provider.WorkflowWriter)
		if err := writer.ValidateWorkflow(in.Workflow); err != nil {
			return provider.Safe(err)
		}
		return writer.SaveWorkflow(ctx, n, in.FileName, in.Workflow, in.Overwrite)
	case "upload":
		if !cap.FileUpload {
			break
		}
		name := r.URL.Query().Get("name")
		if name == "" || strings.ContainsAny(name, "/\\\r\n") {
			break
		}
		res.FileName, err = d.(provider.FileUploader).UploadFile(ctx, n, name, r.Header.Get("Content-Type"), r.Body)
		return err
	case "validate", "submit":
		p := in.Pipeline
		if p == nil || p.Provider != n.Provider || !slices.Contains(cap.Kinds, p.Kind) || !b.allows(ctx, *p) {
			break
		}
		if err := b.driver.ValidateConfig(p.Config); err != nil {
			return provider.Safe(err)
		}
		if op == "validate" {
			if b.driver.Schema != nil {
				res.Schema = b.driver.Schema(p.Config)
			}
			return nil
		}
		if in.JobID == "" || len(in.Input) == 0 {
			break
		}
		if b.driver.ValidateInput != nil {
			if err := b.driver.ValidateInput(p.Config, in.Input); err != nil {
				return provider.Safe(err)
			}
		}
		res.RemoteID, err = d.Submit(ctx, n, *p, in.Input, in.JobID)
		return err
	case "wait":
		if in.RemoteID == "" {
			break
		}
		res.Artifacts, err = d.Wait(ctx, n, in.RemoteID)
		return err
	case "cancel":
		if in.RemoteID == "" {
			break
		}
		return d.Cancel(ctx, n, in.RemoteID)
	}
	return provider.Safe(errors.New("Client 未授权该操作、管线或类型"))
}

// Ignore only the server-assigned source annotation. An automatic pipeline
// must still contain the actual graph this resource discovered at that path.
func fingerprint(kind model.PipelineKind, raw json.RawMessage) string {
	var config map[string]json.RawMessage
	if json.Unmarshal(raw, &config) != nil || config == nil {
		return ""
	}
	delete(config, "source")
	body, _ := json.Marshal(config)
	return model.Pipeline{Kind: kind, Config: body}.Digest()
}

func (b *binding) discover(ctx context.Context) (*model.NodeDiscovery, error) {
	d, err := b.driver.Driver.(provider.Discoverer).Discover(ctx, b.local)
	if err != nil {
		return nil, err
	}
	allowed := map[string]string{}
	filtered := d.Workflows[:0]
	for _, w := range d.Workflows {
		if w.Executable {
			if !slices.Contains(b.public.Capability.Kinds, w.Kind) {
				continue
			}
			if err := b.driver.ValidateConfig(w.Config); err != nil {
				return nil, err
			}
			if b.driver.Schema != nil {
				w.InputSchema = b.driver.Schema(w.Config)
			}
			allowed["workflows/"+w.Path] = fingerprint(w.Kind, w.Config)
		}
		filtered = append(filtered, w)
	}
	for i, msg := range d.Warnings {
		d.Warnings[i] = b.redact(msg)
	}
	d.Workflows = filtered
	b.mu.Lock()
	b.workflows = allowed
	b.mu.Unlock()
	return &d, nil
}

func (b *binding) allows(ctx context.Context, p model.Pipeline) bool {
	if slices.Contains(b.public.Pipelines, p.Name) {
		return true
	}
	if !b.public.AutoPipelines {
		return false
	}
	var config struct {
		Source model.PipelineSource `json:"source"`
	}
	if json.Unmarshal(p.Config, &config) != nil || config.Source.Provider != p.Provider || config.Source.Path == "" {
		return false
	}
	b.mu.RLock()
	empty := b.workflows == nil
	b.mu.RUnlock()
	if empty {
		if _, err := b.discover(ctx); err != nil {
			return false
		}
	}
	b.mu.RLock()
	defer b.mu.RUnlock()
	hash, ok := b.workflows[config.Source.Path]
	return ok && hash != "" && hash == fingerprint(p.Kind, p.Config)
}

// Record execution metadata only. Never serialize the request, workflow, or
// provider response into the logs, even with debug enabled.
func (w *Worker) logOperation(ctx context.Context, b *binding, op string, in provider.Request, res provider.Response, start time.Time, err error) {
	level := slog.LevelDebug
	message := "执行接口调用完成"
	switch op {
	case "submit":
		level, message = slog.LevelInfo, "上游已接单"
	case "wait":
		level, message = slog.LevelInfo, "上游已完成"
	case "cancel":
		level, message = slog.LevelInfo, "上游已取消"
	case "workflow":
		level, message = slog.LevelInfo, "工作流已写入"
	}
	if err != nil {
		message = "执行接口调用失败"
		if op != "check" && op != "discover" && op != "validate" {
			level = slog.LevelWarn
		}
		if ctx.Err() != nil {
			level, message = slog.LevelDebug, "调用已中断"
		}
	}
	if !w.logger.Enabled(ctx, level) {
		return
	}
	var fields []any
	if in.JobID != "" {
		fields = append(fields, "job_id", in.JobID)
	}
	fields = append(fields, "resource_id", b.public.ID)
	if in.Pipeline != nil {
		fields = append(fields, "pipeline", in.Pipeline.Name)
	}
	if level == slog.LevelDebug || err != nil {
		fields = append(fields, "op", op)
	}
	if err != nil {
		fields = append(fields, "code", provider.ErrorCode(err), "error", b.redact(err.Error()))
	}
	if op == "wait" && err == nil {
		fields = append(fields, "artifacts", len(res.Artifacts))
	}
	if op != "submit" {
		fields = append(fields, "elapsed_ms", time.Since(start).Milliseconds())
	}
	w.logger.Log(ctx, level, message, fields...)
}
