package scheduler

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"mahoujin/client/provider/comfyui"
	"mahoujin/server/internal/model"
	"mahoujin/server/internal/provider"
	"mahoujin/server/internal/store"
)

type controlledProvider struct {
	mu          sync.Mutex
	submitErr   error
	cancelErr   error
	blockWait   bool
	submitCalls int
	cancelCalls int
	downloads   int
}

func (p *controlledProvider) Check(context.Context, model.Node) error { return nil }

func (p *controlledProvider) Submit(_ context.Context, _ model.Node, _ model.Pipeline, _ []byte, jobID string) (string, error) {
	p.mu.Lock()
	p.submitCalls++
	p.mu.Unlock()
	if p.submitErr != nil {
		return "", p.submitErr
	}
	return "remote-" + jobID, nil
}

func (p *controlledProvider) Wait(ctx context.Context, _ model.Node, _ string) ([]provider.RemoteArtifact, error) {
	if p.blockWait {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return []provider.RemoteArtifact{{Name: "result.png", MediaType: "image/png", Reference: "full-reference"}}, nil
}

func (p *controlledProvider) Download(_ context.Context, _ model.Node, _ provider.RemoteArtifact, destination io.Writer) error {
	p.mu.Lock()
	p.downloads++
	p.mu.Unlock()
	_, err := io.WriteString(destination, "image")
	return err
}

func (p *controlledProvider) Cancel(context.Context, model.Node, string) error {
	p.mu.Lock()
	p.cancelCalls++
	p.mu.Unlock()
	return p.cancelErr
}

func setupSafetyScheduler(t *testing.T, implementation *controlledProvider) (*store.Store, *Scheduler, context.CancelFunc, chan error) {
	t.Helper()
	storage, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if err := storage.CreatePipeline(context.Background(), model.Pipeline{Name: "image", Kind: model.PipelineKindImage,
		Provider: model.ProviderComfyUI, Config: []byte(`{"workflow":{"1":{}}}`), CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := storage.CreateNode(context.Background(), model.Node{ID: "node-a", Name: "node-a", Provider: model.ProviderComfyUI,
		BaseURL: "http://127.0.0.1", HostID: "host-a", Pipelines: []string{"image"}, Enabled: true,
		Health: model.HealthUnknown, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	scheduler := New(storage, provider.NewRegistry(comfyui.Definition(implementation)), t.TempDir(), slog.New(slog.DiscardHandler))
	scheduler.interval = 5 * time.Millisecond
	scheduler.probeEvery = time.Hour
	scheduler.jobTimeout = 5 * time.Second
	runContext, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- scheduler.Run(runContext) }()
	return storage, scheduler, cancel, done
}

func createSafetyJob(t *testing.T, storage *store.Store, id string, attempts int) {
	t.Helper()
	now := time.Now()
	if _, _, err := storage.CreateJob(context.Background(), model.Job{ID: id, IdempotencyKey: id, Pipeline: "image",
		Kind: model.PipelineKindImage, Provider: model.ProviderComfyUI, Input: []byte(`{}`), Status: model.JobQueued,
		MaxAttempts: attempts, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
}

func waitForJobStatus(t *testing.T, storage *store.Store, id string, status model.JobStatus) model.Job {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		job, err := storage.GetJob(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		if job.Status == status {
			return job
		}
		time.Sleep(10 * time.Millisecond)
	}
	job, _ := storage.GetJob(context.Background(), id)
	t.Fatalf("job %s did not reach %s: %#v", id, status, job)
	return model.Job{}
}

func waitForRemoteJob(t *testing.T, storage *store.Store, id string) model.Job {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		job, err := storage.GetJob(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		if job.Status == model.JobRunning && job.RemoteJobID != "" {
			return job
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("job %s did not save remote id", id)
	return model.Job{}
}

func stopSafetyScheduler(t *testing.T, cancel context.CancelFunc, done chan error) {
	t.Helper()
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestUncertainSubmissionQuarantinesWithoutRetry(t *testing.T) {
	implementation := &controlledProvider{submitErr: errors.New("response lost after submit")}
	storage, _, cancel, done := setupSafetyScheduler(t, implementation)
	defer storage.Close()
	defer stopSafetyScheduler(t, cancel, done)
	createSafetyJob(t, storage, "job-0", 3)
	job := waitForJobStatus(t, storage, "job-0", model.JobFailed)
	implementation.mu.Lock()
	calls := implementation.submitCalls
	implementation.mu.Unlock()
	if calls != 1 {
		t.Fatalf("uncertain submission was retried %d times", calls)
	}
	blocked, err := storage.HostBlocked(context.Background(), "host-a")
	if err != nil || !blocked {
		t.Fatalf("host was not quarantined: blocked=%v err=%v", blocked, err)
	}
	createSafetyJob(t, storage, "job-1", 1)
	time.Sleep(100 * time.Millisecond)
	second, _ := storage.GetJob(context.Background(), "job-1")
	if second.Status != model.JobQueued {
		t.Fatalf("blocked host accepted another job: %#v", second)
	}
	if !strings.Contains(job.Error, "主机已锁定") {
		t.Fatalf("job does not explain host lock: %s", job.Error)
	}
}

func TestRejectedSubmissionDoesNotBlockHost(t *testing.T) {
	implementation := &controlledProvider{submitErr: provider.Safe(errors.New("invalid prompt"))}
	storage, _, cancel, done := setupSafetyScheduler(t, implementation)
	defer storage.Close()
	defer stopSafetyScheduler(t, cancel, done)
	for _, id := range []string{"A", "B"} {
		createSafetyJob(t, storage, id, 3)
		job := waitForJobStatus(t, storage, id, model.JobFailed)
		if job.Attempt != 1 || job.Error != "invalid prompt" {
			t.Fatalf("unexpected rejection: %+v", job)
		}
	}
	if blocked, err := storage.HostBlocked(t.Context(), "host-a"); err != nil || blocked {
		t.Fatalf("rejection blocked host: blocked=%v err=%v", blocked, err)
	}
}

func TestPartialSubmissionHoldsHostUntilQueueConfirmation(t *testing.T) {
	for name, confirmed := range map[string]bool{"confirmed": true, "queue unavailable": false} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			var submissions, interrupts atomic.Int32
			var release atomic.Bool
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.Method + " " + r.URL.Path {
				case "POST /a/prompt":
					if submissions.Add(1) == 1 {
						io.WriteString(w, `{"prompt_id":"p1","node_errors":{"94":{"errors":[{}]}}}`)
						return
					}
					io.WriteString(w, `{"prompt_id":"ok"}`)
				case "GET /a/queue":
					if !release.Load() {
						io.WriteString(w, `{"queue_running":[[1,"p1"]],"queue_pending":[]}`)
					} else if confirmed {
						io.WriteString(w, `{"queue_running":[],"queue_pending":[]}`)
					} else {
						http.Error(w, "offline", http.StatusBadGateway)
					}
				case "POST /a/interrupt":
					interrupts.Add(1)
				case "POST /b/prompt":
					io.WriteString(w, `{"prompt_id":"ok"}`)
				case "GET /a/history/ok", "GET /b/history/ok":
					io.WriteString(w, `{"ok":{"status":{"completed":true},"outputs":{"9":{"images":[{"filename":"ok.png"}]}}}}`)
				case "GET /a/view", "GET /b/view":
					io.WriteString(w, "png")
				default:
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			db := filepath.Join(t.TempDir(), "jobs.db")
			storage, err := store.Open(db)
			if err != nil {
				t.Fatal(err)
			}
			defer storage.Close()
			s := New(storage, provider.NewRegistry(comfyui.Definition(comfyui.NewClient())), t.TempDir(), nil)
			defer s.workers.Wait()
			defer release.Store(true)
			now := time.Now()
			for _, p := range []string{"image", "other"} {
				if err := storage.CreatePipeline(ctx, model.Pipeline{Name: p, Kind: model.PipelineKindImage,
					Provider: model.ProviderComfyUI, Config: []byte(`{"workflow":{"1":{}}}`), CreatedAt: now, UpdatedAt: now}); err != nil {
					t.Fatal(err)
				}
			}
			for _, node := range []model.Node{
				{ID: "a", HostID: "host-a", Pipelines: []string{"image"}},
				{ID: "b", HostID: "host-b", Pipelines: []string{"other"}},
			} {
				node.BaseURL, node.Provider = server.URL+"/"+node.ID, model.ProviderComfyUI
				node.Enabled, node.Health = true, model.HealthOnline
				node.ClientID, node.LastHeartbeatAt = node.ID, &now
				if err := storage.CreateNode(ctx, node); err != nil {
					t.Fatal(err)
				}
			}
			createSafetyJob(t, storage, "A", 3)
			s.dispatch(ctx)
			// Wait until the first response has been processed, even on the buggy path.
			deadline := time.Now().Add(3 * time.Second)
			for interrupts.Load() == 0 && s.isActive("A") && time.Now().Before(deadline) {
				time.Sleep(time.Millisecond)
			}
			if err := s.Cancel(ctx, "A"); err != nil {
				t.Fatal(err)
			}
			createSafetyJob(t, storage, "B", 1)
			if _, _, err := storage.CreateJob(ctx, model.Job{ID: "C", IdempotencyKey: "C", Pipeline: "other",
				Kind: model.PipelineKindImage, Provider: model.ProviderComfyUI, Input: []byte(`{}`), Status: model.JobQueued,
				MaxAttempts: 1, CreatedAt: now, UpdatedAt: now}); err != nil {
				t.Fatal(err)
			}
			s.dispatch(ctx)
			waitForJobStatus(t, storage, "C", model.JobSucceeded)
			if b, err := storage.GetJob(ctx, "B"); err != nil || b.Status != model.JobQueued || submissions.Load() != 1 || interrupts.Load() != 1 {
				t.Fatalf("before confirmation: B=%+v submissions=%d interrupts=%d err=%v", b, submissions.Load(), interrupts.Load(), err)
			}

			// Capture exactly the durable state a restart during cancellation would see.
			snapshot := filepath.Join(t.TempDir(), "restart.db")
			if !confirmed {
				conn, err := sql.Open("sqlite", db)
				if err != nil {
					t.Fatal(err)
				}
				defer conn.Close()
				if _, err := conn.ExecContext(ctx, "VACUUM INTO ?", snapshot); err != nil {
					t.Fatal(err)
				}
			}
			release.Store(true)
			s.workers.Wait()
			a := waitForJobStatus(t, storage, "A", model.JobFailed)
			if a.RemoteJobID != "p1" || !strings.Contains(a.Error, "94") || a.Attempt != 1 {
				t.Fatalf("partial failure lost: %+v", a)
			}
			if blocked, err := storage.HostBlocked(ctx, "host-a"); err != nil || blocked == confirmed {
				t.Fatalf("blocked=%v confirmed=%v err=%v", blocked, confirmed, err)
			}
			s.dispatch(ctx)
			if confirmed {
				waitForJobStatus(t, storage, "B", model.JobSucceeded)
				return
			}
			if b, err := storage.GetJob(ctx, "B"); err != nil || b.Status != model.JobQueued {
				t.Fatalf("host released without confirmation: B=%+v err=%v", b, err)
			}
			testRestartDuringPartialCleanup(t, snapshot)
		})
	}
}

func testRestartDuringPartialCleanup(t *testing.T, snapshot string) {
	t.Helper()
	ctx := t.Context()
	storage, err := store.Open(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	defer storage.Close()
	// Wait would return a successful partial output. Only cancellation is valid.
	implementation := &controlledProvider{cancelErr: context.DeadlineExceeded}
	s := New(storage, provider.NewRegistry(comfyui.Definition(implementation)), t.TempDir(), nil)
	if err := storage.FailOrphanedSubmissions(ctx); err != nil {
		t.Fatal(err)
	}
	s.dispatch(ctx)
	s.workers.Wait()
	s.dispatch(ctx)
	s.workers.Wait()
	a := waitForJobStatus(t, storage, "A", model.JobFailed)
	if a.RemoteJobID != "p1" || !strings.Contains(a.Error, "94") || len(a.Artifacts) != 0 ||
		implementation.downloads != 0 || implementation.submitCalls != 0 || implementation.cancelCalls != 1 {
		t.Fatalf("restart accepted partial output or resubmitted: %+v", a)
	}
	if blocked, err := storage.HostBlocked(ctx, "host-a"); err != nil || !blocked {
		t.Fatalf("restart did not quarantine host: blocked=%v err=%v", blocked, err)
	}
	if b, err := storage.GetJob(ctx, "B"); err != nil || b.Status != model.JobQueued {
		t.Fatalf("restart released host without confirmation: B=%+v err=%v", b, err)
	}
}

func TestCancelFailureQuarantinesHost(t *testing.T) {
	implementation := &controlledProvider{blockWait: true, cancelErr: errors.New("offline")}
	storage, scheduler, cancel, done := setupSafetyScheduler(t, implementation)
	defer storage.Close()
	defer stopSafetyScheduler(t, cancel, done)
	createSafetyJob(t, storage, "job-0", 1)
	job := waitForRemoteJob(t, storage, "job-0")
	err := scheduler.Cancel(context.Background(), job.ID)
	if !errors.Is(err, ErrCancellationUnconfirmed) {
		t.Fatalf("expected unconfirmed cancellation, got %v", err)
	}
	job = waitForJobStatus(t, storage, "job-0", model.JobCancelled)
	blocked, _ := storage.HostBlocked(context.Background(), "host-a")
	if !blocked {
		t.Fatal("failed remote cancellation did not block host")
	}
	implementation.mu.Lock()
	calls := implementation.cancelCalls
	implementation.mu.Unlock()
	if calls != 1 {
		t.Fatalf("cancel calls=%d", calls)
	}
}

func TestArtifactResumeDoesNotDuplicateDownload(t *testing.T) {
	implementation := &controlledProvider{}
	storage, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer storage.Close()
	now := time.Now()
	if err := storage.CreatePipeline(t.Context(), model.Pipeline{Name: "image", Kind: model.PipelineKindImage, Provider: model.ProviderComfyUI, Config: []byte(`{}`)}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := storage.CreateJob(context.Background(), model.Job{ID: "job-0", IdempotencyKey: "job-0",
		Pipeline: "image", Kind: model.PipelineKindImage, Provider: model.ProviderComfyUI, Input: []byte(`{}`),
		Status: model.JobRunning, Attempt: 1, MaxAttempts: 1, NodeID: "node", HostID: "host", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	scheduler := New(storage, provider.NewRegistry(comfyui.Definition(implementation)), t.TempDir(), slog.New(slog.DiscardHandler))
	remote := provider.RemoteArtifact{Name: "same.png", MediaType: "image/png", Reference: "full-reference"}
	for range 2 {
		if err := scheduler.saveArtifact(context.Background(), implementation, model.Node{}, "job-0", remote, ""); err != nil {
			t.Fatal(err)
		}
	}
	artifacts, err := storage.ListArtifacts(context.Background(), "job-0")
	if err != nil || len(artifacts) != 1 {
		t.Fatalf("artifacts=%#v err=%v", artifacts, err)
	}
	implementation.mu.Lock()
	downloads := implementation.downloads
	implementation.mu.Unlock()
	if downloads != 1 {
		t.Fatalf("artifact downloaded %d times", downloads)
	}
}
