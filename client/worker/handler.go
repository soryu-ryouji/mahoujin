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
	"slices"
	"strings"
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
	public model.ClientResource
	local  model.Node
	driver provider.Definition
	secret string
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

// Resources returns a detached snapshot of the active bindings. Modifying it cannot
// change the allowlist enforced by running handlers.
func (w *Worker) Resources() []model.ClientResource {
	result := slices.Clone(w.resources)
	for i := range result {
		result[i].Pipelines = slices.Clone(result[i].Pipelines)
		result[i].Capability.Kinds = slices.Clone(result[i].Capability.Kinds)
		result[i].Capability.Example = slices.Clone(result[i].Capability.Example)
		if len(result[i].Publications) > 0 {
			raw, _ := json.Marshal(result[i].Publications)
			result[i].Publications = nil
			_ = json.Unmarshal(raw, &result[i].Publications)
		}
	}
	return result
}

// Check probes a local binding with the same driver and credentials as the
// authenticated check operation. The raw provider error is private to Client.
func (w *Worker) Check(ctx context.Context, id string) error {
	b := w.byID[id]
	if b == nil || !b.public.Enabled {
		return errors.New("资源不存在或已停用")
	}
	return b.driver.Driver.Check(ctx, b.local)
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
	stream := op == "wait" && in.JobID != "" && r.Header.Get("Accept") == provider.WaitStream
	encoder := json.NewEncoder(out)
	if stream {
		out.Header().Set("Content-Type", provider.WaitStream)
		controller := http.NewResponseController(out)
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		r = r.WithContext(provider.WithProgress(ctx, in.JobID, func(p provider.Progress) {
			p.Node = b.redact(p.Node)
			if encoder.Encode(provider.WaitEvent{Progress: &p}) != nil || controller.Flush() != nil {
				cancel()
			}
		}))
	}
	err := b.execute(r, op, in, &result)
	w.logOperation(r.Context(), b, op, in, result, start, err)
	if err != nil {
		result.Code = provider.ErrorCode(err)
		result.Error = b.redact(err.Error())
	}
	if stream {
		_ = encoder.Encode(provider.WaitEvent{Result: &result})
		return
	}
	out.Header().Set("Content-Type", "application/json")
	_ = encoder.Encode(result)
}

func (b *binding) redact(message string) string {
	if b.secret != "" {
		message = strings.ReplaceAll(message, b.secret, "[redacted]")
	}
	return strings.ReplaceAll(message, b.local.BaseURL, "[upstream]")
}

func (b *binding) execute(r *http.Request, op string, in provider.Request, res *provider.Response) error {
	ctx, n, d, cap := r.Context(), b.local, b.driver.Driver, b.public.Capability
	var err error
	switch op {
	case "check":
		return d.Check(ctx, n)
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
	case "submit":
		p := in.Pipeline
		if p == nil || p.Provider != n.Provider || !slices.Contains(cap.Kinds, p.Kind) || !b.allows(*p) {
			break
		}
		if err := b.driver.ValidateConfig(p.Config); err != nil {
			return provider.Safe(err)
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

func (b *binding) allows(p model.Pipeline) bool {
	for _, pub := range b.public.Publications {
		if pub.Name == p.Name {
			return pub.Definition.Revision() == p.Digest()
		}
	}
	return false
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
	}
	if err != nil {
		message = "执行接口调用失败"
		if op != "check" {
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
