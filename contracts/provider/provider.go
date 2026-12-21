package provider

import (
	"context"
	"encoding/json"
	"errors"
	"io"

	"mahoujin/contracts/model"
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
	Name      string `json:"name"`
	MediaType string `json:"mediaType"`
	Reference string `json:"reference"`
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

var ErrWorkflowExists = errors.New("workflow already exists")

// WorkflowWriter is implemented by providers that can persist workflows back
// to the resource machine.
type WorkflowWriter interface {
	ValidateWorkflow([]byte) error
	SaveWorkflow(ctx context.Context, node model.Node, fileName string, body []byte, overwrite bool) error
}

// FileUploader 实现任务输入文件的上传：调度到节点后，把 dataDir 里的文件送到
// 远端（例如 ComfyUI 的 input 目录），返回远端文件名供 workflow 模板替换。
type FileUploader interface {
	UploadFile(ctx context.Context, node model.Node, name, mediaType string, data io.Reader) (string, error)
}

type Descriptor = model.Capability

const (
	Host  = "host"
	Slots = "slots"
)

type Definition struct {
	Descriptor
	Driver         Provider
	ValidateConfig func(json.RawMessage) error
	ValidateInput  func(config, input json.RawMessage) error
	Schema         func(config json.RawMessage) *model.InputSchema
}

// Only these typed operations cross the Client boundary. URLs and credentials
// are resolved by the Client and never appear in an execution request.
const Prefix = "/worker/v1/resources/"
const JobHeader = "X-Mahoujin-Job-ID"
const BindingHeader = "X-Mahoujin-Binding"

type Request struct {
	Pipeline  *model.Pipeline `json:"pipeline,omitempty"`
	Input     json.RawMessage `json:"input,omitempty"`
	JobID     string          `json:"jobId,omitempty"`
	RemoteID  string          `json:"remoteId,omitempty"`
	Artifact  *RemoteArtifact `json:"artifact,omitempty"`
	FileName  string          `json:"fileName,omitempty"`
	Workflow  json.RawMessage `json:"workflow,omitempty"`
	Overwrite bool            `json:"overwrite,omitempty"`
}

type Response struct {
	Error     string               `json:"error,omitempty"`
	Code      string               `json:"code,omitempty"`
	RemoteID  string               `json:"remoteId,omitempty"`
	Discovery *model.NodeDiscovery `json:"discovery,omitempty"`
	Schema    *model.InputSchema   `json:"schema,omitempty"`
	Artifacts []RemoteArtifact     `json:"artifacts,omitempty"`
	FileName  string               `json:"fileName,omitempty"`
}

func ErrorCode(err error) string {
	switch {
	case errors.Is(err, ErrWorkflowExists):
		return "exists"
	case IsRetryable(err):
		return "retryable"
	case IsSafe(err):
		return "safe"
	case IsRemoteStatus(err):
		return "terminal"
	default:
		return "unknown"
	}
}

func (r Response) Err() error {
	if r.Code == "" && r.Error == "" {
		return nil
	}
	err := errors.New(r.Error)
	switch r.Code {
	case "exists":
		return ErrWorkflowExists
	case "retryable":
		return Retryable(err)
	case "safe":
		return Safe(err)
	case "terminal":
		return RemoteStatus(err)
	default:
		return err
	}
}
