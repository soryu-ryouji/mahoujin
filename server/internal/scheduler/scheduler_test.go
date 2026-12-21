package scheduler

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"mahoujin/client/provider/comfyui"
	"mahoujin/server/internal/model"
	"mahoujin/server/internal/provider"
	"mahoujin/server/internal/store"
)

type fakeProvider struct {
	mu          sync.Mutex
	hostActive  map[string]int
	hostMaximum map[string]int
	global      int
	globalMax   int
	submitted   map[string]string
	waiting     map[string]string
	violations  []string
	started     time.Time
	events      []string
}

func newFakeProvider() *fakeProvider {
	return &fakeProvider{hostActive: map[string]int{}, hostMaximum: map[string]int{}, submitted: map[string]string{}, waiting: map[string]string{}, started: time.Now()}
}

func (f *fakeProvider) Check(context.Context, model.Node) error { return nil }

func (f *fakeProvider) Submit(_ context.Context, node model.Node, _ model.Pipeline, _ []byte, jobID string) (string, error) {
	f.mu.Lock()
	f.submitted[jobID] = node.ID
	f.events = append(f.events, fmt.Sprintf("%s submit %s %s", time.Since(f.started), node.HostID, jobID))
	f.mu.Unlock()
	return "remote-" + jobID, nil
}

func (f *fakeProvider) Wait(ctx context.Context, node model.Node, remoteID string) ([]provider.RemoteArtifact, error) {
	f.mu.Lock()
	if existing := f.waiting[node.HostID]; existing != "" {
		f.violations = append(f.violations, existing+" + "+remoteID)
	}
	f.waiting[node.HostID] = remoteID
	f.hostActive[node.HostID]++
	f.events = append(f.events, fmt.Sprintf("%s wait-start %s %s", time.Since(f.started), node.HostID, remoteID))
	f.global++
	if f.hostActive[node.HostID] > f.hostMaximum[node.HostID] {
		f.hostMaximum[node.HostID] = f.hostActive[node.HostID]
	}
	if f.global > f.globalMax {
		f.globalMax = f.global
	}
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		f.hostActive[node.HostID]--
		delete(f.waiting, node.HostID)
		f.global--
		f.events = append(f.events, fmt.Sprintf("%s wait-end %s %s", time.Since(f.started), node.HostID, remoteID))
		f.mu.Unlock()
	}()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(80 * time.Millisecond):
	}
	return []provider.RemoteArtifact{{Name: "result.png", MediaType: "image/png", Reference: node.ID}}, nil
}

func (f *fakeProvider) Download(_ context.Context, _ model.Node, artifact provider.RemoteArtifact, destination io.Writer) error {
	_, err := io.WriteString(destination, "image from "+artifact.Reference)
	return err
}

func (f *fakeProvider) Cancel(context.Context, model.Node, string) error { return nil }

func TestSchedulerRunsHostsInParallelAndSerializesEachHost(t *testing.T) {
	storage, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer storage.Close()
	ctx := context.Background()
	now := time.Now()
	pipeline := model.Pipeline{Name: "image", Kind: model.PipelineKindImage, Provider: model.ProviderComfyUI,
		Config: []byte(`{"workflow":{"1":{}}}`), CreatedAt: now, UpdatedAt: now}
	if err := storage.CreatePipeline(ctx, pipeline); err != nil {
		t.Fatal(err)
	}
	for _, node := range []model.Node{
		{ID: "node-a1", Name: "a1", HostID: "host-a"},
		{ID: "node-a2", Name: "a2", HostID: "host-a"},
		{ID: "node-b1", Name: "b1", HostID: "host-b"},
	} {
		node.Provider = model.ProviderComfyUI
		node.BaseURL = "http://127.0.0.1"
		node.Pipelines = []string{"image"}
		node.Enabled = true
		node.Health = model.HealthUnknown
		node.CreatedAt, node.UpdatedAt = now, now
		if err := storage.CreateNode(ctx, node); err != nil {
			t.Fatal(err)
		}
	}
	for index := 0; index < 6; index++ {
		job := model.Job{ID: fmt.Sprintf("job-%d", index), IdempotencyKey: fmt.Sprintf("key-%d", index),
			Pipeline: "image", Kind: model.PipelineKindImage, Provider: model.ProviderComfyUI,
			Input: []byte(`{"prompt":"test"}`), Status: model.JobQueued, MaxAttempts: 1,
			CreatedAt: now.Add(time.Duration(index) * time.Millisecond), UpdatedAt: now}
		if _, _, err := storage.CreateJob(ctx, job); err != nil {
			t.Fatal(err)
		}
	}
	fake := newFakeProvider()
	registry := provider.NewRegistry(comfyui.Definition(fake))
	scheduler := New(storage, registry, t.TempDir(), slog.New(slog.DiscardHandler))
	scheduler.interval = 5 * time.Millisecond
	scheduler.probeEvery = time.Hour
	scheduler.jobTimeout = 5 * time.Second
	runContext, cancelRun := context.WithCancel(context.Background())
	runDone := make(chan error, 1)
	go func() { runDone <- scheduler.Run(runContext) }()
	deadline := time.Now().Add(8 * time.Second)
	for {
		jobs, err := storage.ListJobs(ctx, "", 100)
		if err != nil {
			t.Fatal(err)
		}
		succeeded := 0
		for _, job := range jobs {
			if job.Status == model.JobSucceeded {
				succeeded++
				if len(job.Artifacts) != 1 || job.Artifacts[0].Size == 0 {
					t.Errorf("job %s has invalid artifacts: %#v", job.ID, job.Artifacts)
				}
			}
			if job.Status == model.JobFailed || job.Status == model.JobCancelled {
				t.Errorf("job %s ended as %s: %s", job.ID, job.Status, job.Error)
			}
		}
		if succeeded == 6 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for jobs: %#v", jobs)
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancelRun()
	if err := <-runDone; err != nil {
		t.Fatal(err)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	for host, maximum := range fake.hostMaximum {
		if maximum > 1 {
			t.Errorf("host %s ran %d concurrent jobs; violations=%v events=%v", host, maximum, fake.violations, fake.events)
		}
	}
	if fake.globalMax < 2 {
		t.Errorf("different hosts never ran in parallel; global maximum=%d", fake.globalMax)
	}
	for _, nodeID := range []string{"node-a1", "node-a2", "node-b1"} {
		found := false
		for _, assigned := range fake.submitted {
			if assigned == nodeID {
				found = true
			}
		}
		if !found {
			t.Errorf("node %s was not used; assignments=%v", nodeID, fake.submitted)
		}
	}
}
