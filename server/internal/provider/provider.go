package provider

import (
	"context"
	"errors"
	"fmt"
	"io"

	"mahoujin/server/internal/model"
)

var ErrYuE2NotConfigured = errors.New("YuE2 HTTP API 适配信息尚未配置，请提供实际请求与响应格式")

// SafeError means the provider definitely did not accept any remote work.
type SafeError struct{ Err error }

func (e *SafeError) Error() string { return e.Err.Error() }
func (e *SafeError) Unwrap() error { return e.Err }

func Safe(err error) error {
	if err == nil {
		return nil
	}
	return &SafeError{Err: err}
}

func IsSafe(err error) bool {
	var safe *SafeError
	return errors.As(err, &safe)
}

// RetryableError means no remote work was accepted and the same request can be retried.
type RetryableError struct{ Err error }

func (e *RetryableError) Error() string { return e.Err.Error() }
func (e *RetryableError) Unwrap() error { return e.Err }

func Retryable(err error) error {
	if err == nil {
		return nil
	}
	return &RetryableError{Err: err}
}

func IsRetryable(err error) bool {
	var retryable *RetryableError
	return errors.As(err, &retryable)
}

// RemoteStatusError means the remote job has reached a terminal state.
type RemoteStatusError struct{ Err error }

func (e *RemoteStatusError) Error() string { return e.Err.Error() }
func (e *RemoteStatusError) Unwrap() error { return e.Err }

func RemoteStatus(err error) error {
	if err == nil {
		return nil
	}
	return &RemoteStatusError{Err: err}
}

func IsRemoteStatus(err error) bool {
	var remote *RemoteStatusError
	return errors.As(err, &remote)
}

type RemoteArtifact struct {
	Name      string
	MediaType string
	Reference string
}

type Provider interface {
	Check(ctx context.Context, node model.Node) error
	Submit(ctx context.Context, node model.Node, pipeline model.Pipeline, input []byte, jobID string) (string, error)
	Wait(ctx context.Context, node model.Node, remoteJobID string) ([]RemoteArtifact, error)
	Download(ctx context.Context, node model.Node, artifact RemoteArtifact, destination io.Writer) error
	Cancel(ctx context.Context, node model.Node, remoteJobID string) error
}

type Discoverer interface {
	Discover(ctx context.Context, node model.Node) (model.NodeDiscovery, error)
}

// WorkflowWriter is implemented by providers that can persist workflows back
// to the resource machine.
type WorkflowWriter interface {
	SaveWorkflow(ctx context.Context, node model.Node, fileName string, body []byte, overwrite bool) error
}

type Registry struct {
	providers map[model.Provider]Provider
}

func NewRegistry(comfyui Provider, yue2 Provider) *Registry {
	return &Registry{providers: map[model.Provider]Provider{
		model.ProviderComfyUI: comfyui,
		model.ProviderYuE2:    yue2,
	}}
}

func (r *Registry) Get(provider model.Provider) (Provider, error) {
	implementation, ok := r.providers[provider]
	if !ok {
		return nil, fmt.Errorf("不支持的 Provider: %s", provider)
	}
	return implementation, nil
}

type YuE2 struct{}

func (YuE2) Check(context.Context, model.Node) error {
	return ErrYuE2NotConfigured
}

func (YuE2) Submit(context.Context, model.Node, model.Pipeline, []byte, string) (string, error) {
	return "", ErrYuE2NotConfigured
}

func (YuE2) Wait(context.Context, model.Node, string) ([]RemoteArtifact, error) {
	return nil, ErrYuE2NotConfigured
}

func (YuE2) Download(context.Context, model.Node, RemoteArtifact, io.Writer) error {
	return ErrYuE2NotConfigured
}

func (YuE2) Cancel(context.Context, model.Node, string) error {
	return nil
}
