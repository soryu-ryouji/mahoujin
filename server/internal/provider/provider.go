package provider

import (
	"context"
	"errors"
	"fmt"
	"io"

	"mahoujin/server/internal/model"
)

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
	// Submit may return both a remote ID and an error: work was accepted but
	// must be cancelled, never retried or collected as a successful result.
	// With no ID, only Safe and Retryable guarantee that no work was accepted.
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

// FileUploader 实现任务输入文件的上传：调度到节点后，把 dataDir 里的文件送到
// 远端（例如 ComfyUI 的 input 目录），返回远端文件名供 workflow 模板替换。
type FileUploader interface {
	UploadFile(ctx context.Context, node model.Node, name, mediaType string, data io.Reader) (string, error)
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
