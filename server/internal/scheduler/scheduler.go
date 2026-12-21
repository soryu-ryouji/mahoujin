package scheduler

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"mahoujin/server/internal/model"
	"mahoujin/server/internal/provider"
	"mahoujin/server/internal/store"
)

var errServerStopped = errors.New("server stopped")
var errUserCancelled = errors.New("job cancelled by user")
var ErrCancellationUnconfirmed = errors.New("remote cancellation unconfirmed; host blocked")

type activeJob struct {
	cancel func(error)
}

type Scheduler struct {
	store              *store.Store
	providers          *provider.Registry
	dataDir            string
	logger             *slog.Logger
	interval           time.Duration
	probeEvery         time.Duration
	clientOfflineAfter time.Duration
	jobTimeout         time.Duration
	mu                 sync.Mutex
	active             map[string]activeJob
	workers            sync.WaitGroup
}

func New(store *store.Store, providers *provider.Registry, dataDir string, logger *slog.Logger) *Scheduler {
	if logger == nil {
		logger = slog.Default()
	}
	return &Scheduler{
		store: store, providers: providers, dataDir: dataDir, logger: logger,
		interval: 300 * time.Millisecond, probeEvery: 10 * time.Second, clientOfflineAfter: 30 * time.Second,
		jobTimeout: 30 * time.Minute, active: make(map[string]activeJob),
	}
}

// DataDir 返回 Server 的数据目录；任务输入文件也存放在这里。
func (s *Scheduler) DataDir() string {
	return s.dataDir
}

func (s *Scheduler) Run(ctx context.Context) error {
	if err := s.store.FailOrphanedSubmissions(ctx); err != nil {
		return fmt.Errorf("recover submitted jobs: %w", err)
	}
	s.reconcileRunning(ctx)
	s.probeAll(ctx)
	s.dispatch(ctx)
	dispatchTicker := time.NewTicker(s.interval)
	probeTicker := time.NewTicker(s.probeEvery)
	defer dispatchTicker.Stop()
	defer probeTicker.Stop()
	for {
		select {
		case <-ctx.Done():
			s.stopActive()
			s.workers.Wait()
			return nil
		case <-dispatchTicker.C:
			s.dispatch(ctx)
		case <-probeTicker.C:
			s.probeAll(ctx)
		}
	}
}

func (s *Scheduler) stopActive() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, active := range s.active {
		active.cancel(errServerStopped)
	}
}

func (s *Scheduler) isActive(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, exists := s.active[id]
	return exists
}

func (s *Scheduler) start(job model.Job, node model.Node, pipeline model.Pipeline) {
	ctx, cancelWithCause := context.WithCancelCause(context.Background())
	ctx, cancelTimeout := context.WithTimeout(ctx, s.jobTimeout)
	cancel := func(cause error) {
		cancelWithCause(cause)
		cancelTimeout()
	}
	s.mu.Lock()
	if _, exists := s.active[job.ID]; exists {
		s.mu.Unlock()
		cancel(errServerStopped)
		return
	}
	// A reconciliation list is a snapshot. Recheck the job while holding the
	// active mutex so a completed worker cannot be resurrected after deletion.
	current, err := s.store.GetJob(context.Background(), job.ID)
	if err != nil || current.Status != model.JobRunning {
		s.mu.Unlock()
		cancel(errServerStopped)
		return
	}
	job = current
	s.active[job.ID] = activeJob{cancel: cancel}
	s.workers.Add(1)
	s.mu.Unlock()
	go func() {
		defer s.workers.Done()
		defer cancel(errServerStopped)
		defer func() {
			s.mu.Lock()
			delete(s.active, job.ID)
			s.mu.Unlock()
		}()
		s.execute(ctx, job, node, pipeline)
	}()
}

// reconcileRunning restores jobs whose database state outlived their worker.
// A running row without a worker deliberately remains a host lock until it is
// resumed or quarantined; it is never treated as free capacity.
func (s *Scheduler) reconcileRunning(ctx context.Context) {
	jobs, err := s.store.ListRunningJobs(ctx)
	if err != nil {
		s.logger.Error("list jobs for reconciliation", "error", err)
		return
	}
	for _, job := range jobs {
		if s.isActive(job.ID) {
			continue
		}
		if job.RemoteJobID == "" {
			if err := s.quarantineJob(job, model.JobFailed, "提交结果未确认，远端任务状态未知"); err != nil {
				s.logger.Error("quarantine orphaned submission", "job_id", job.ID, "error", err)
			}
			continue
		}
		node, err := s.store.GetNode(ctx, job.NodeID)
		if err != nil {
			s.logger.Error("resume job node unavailable", "job_id", job.ID, "error", err)
			continue
		}
		// Already submitted: neither cancellation nor collection needs the current workflow.
		s.start(job, node, model.Pipeline{})
	}
}

func (s *Scheduler) dispatch(ctx context.Context) {
	s.reconcileRunning(ctx)
	jobs, err := s.store.ListJobs(ctx, model.JobQueued, 10000)
	if err != nil {
		s.logger.Error("list queued jobs", "error", err)
		return
	}
	slices.Reverse(jobs)
	if len(jobs) == 0 {
		return
	}
	nodes, err := s.store.ListNodes(ctx)
	if err != nil {
		s.logger.Error("list schedulable nodes", "error", err)
		return
	}
	running, err := s.store.ListRunningJobs(ctx)
	if err != nil {
		s.logger.Error("list running jobs", "error", err)
		return
	}
	busyHosts := make(map[string]bool, len(running))
	busyNodes := make(map[string]bool, len(running))
	for _, job := range running {
		busyHosts[job.HostID] = true
		busyNodes[job.NodeID] = true
	}
	for _, node := range nodes {
		if node.Blocked {
			busyHosts[node.HostID] = true
		}
	}
	for _, job := range jobs {
		if s.isActive(job.ID) {
			continue
		}
		node, ok := chooseNode(nodes, job, busyHosts, busyNodes)
		if !ok {
			continue
		}
		claimed, err := s.store.ClaimJob(ctx, job.ID, node, job.Pipeline, time.Now())
		if err != nil {
			s.logger.Error("claim job", "job_id", job.ID, "node_id", node.ID, "error", err)
			continue
		}
		if !claimed {
			continue
		}
		busyHosts[node.HostID] = true
		busyNodes[node.ID] = true
		claimedJob, err := s.store.GetJob(ctx, job.ID)
		if err != nil {
			s.logger.Error("read claimed job", "job_id", job.ID, "error", err)
			if _, requeueErr := s.store.GetJob(context.Background(), job.ID); requeueErr == nil {
				_ = s.store.RequeueJob(context.Background(), job.ID, "认领后读取任务失败，尚未提交远端")
			}
			continue
		}
		pipeline, err := s.store.GetPipeline(ctx, job.Pipeline)
		if err != nil {
			_ = s.store.FinishJob(context.Background(), job.ID, model.JobFailed, "管线不存在，尚未提交远端")
			continue
		}
		s.start(claimedJob, node, pipeline)
	}
}

func chooseNode(nodes []model.Node, job model.Job, busyHosts, busyNodes map[string]bool) (model.Node, bool) {
	candidates := []model.Node{}
	for _, node := range nodes {
		if !node.Enabled || node.Blocked || node.Health != model.HealthOnline || node.Provider != job.Provider ||
			busyHosts[node.HostID] || busyNodes[node.ID] || !slices.Contains(node.Pipelines, job.Pipeline) {
			continue
		}
		candidates = append(candidates, node)
	}
	if len(candidates) == 0 {
		return model.Node{}, false
	}
	slices.SortStableFunc(candidates, func(a, b model.Node) int {
		if a.LastAssignedAt == nil && b.LastAssignedAt != nil {
			return -1
		}
		if a.LastAssignedAt != nil && b.LastAssignedAt == nil {
			return 1
		}
		if a.LastAssignedAt != nil && b.LastAssignedAt != nil {
			if comparison := a.LastAssignedAt.Compare(*b.LastAssignedAt); comparison != 0 {
				return comparison
			}
		}
		return strings.Compare(a.ID, b.ID)
	})
	return candidates[0], true
}

func (s *Scheduler) probeAll(ctx context.Context) {
	if removed, err := s.store.RemoveStaleClientNodes(ctx, time.Now().Add(-s.clientOfflineAfter)); err != nil {
		s.logger.Error("remove stale client resources", "error", err)
	} else if removed > 0 {
		s.logger.Info("removed resources of offline clients", "count", removed)
	}
	nodes, err := s.store.ListNodes(ctx)
	if err != nil {
		s.logger.Error("list nodes for probing", "error", err)
		return
	}
	var checks sync.WaitGroup
	for _, node := range nodes {
		checks.Add(1)
		go func() {
			defer checks.Done()
			if err := s.CheckNode(ctx, node.ID); err != nil && !errors.Is(err, context.Canceled) {
				s.logger.Debug("node probe failed", "node_id", node.ID, "error", err)
			}
		}()
	}
	checks.Wait()
}

func (s *Scheduler) CheckNode(ctx context.Context, id string) error {
	node, err := s.store.GetNode(ctx, id)
	if err != nil {
		return err
	}
	implementation, err := s.providers.Get(node.Provider)
	if err == nil {
		err = implementation.Check(ctx, node)
	}
	health := model.HealthOnline
	message := "连接正常"
	if err != nil {
		health = model.HealthOffline
		message = err.Error()
	}
	if updateErr := s.store.UpdateNodeHealth(ctx, id, node.Provider, node.BaseURL, health, message, time.Now()); updateErr != nil {
		return updateErr
	}
	return err
}

func (s *Scheduler) DiscoverNode(ctx context.Context, id string) (model.NodeDiscovery, error) {
	node, err := s.store.GetNode(ctx, id)
	if err != nil {
		return model.NodeDiscovery{}, err
	}
	implementation, err := s.providers.Get(node.Provider)
	if err != nil {
		return model.NodeDiscovery{}, err
	}
	discoverer, ok := implementation.(provider.Discoverer)
	if !ok {
		return model.NodeDiscovery{}, fmt.Errorf("Provider %s 不支持资源发现", node.Provider)
	}
	return discoverer.Discover(ctx, node)
}

func (s *Scheduler) SaveWorkflow(ctx context.Context, id, fileName string, body []byte, overwrite bool) (model.Node, error) {
	node, err := s.store.GetNode(ctx, id)
	if err != nil {
		return model.Node{}, err
	}
	implementation, err := s.providers.Get(node.Provider)
	if err != nil {
		return node, err
	}
	writer, ok := implementation.(provider.WorkflowWriter)
	if !ok {
		return node, fmt.Errorf("Provider %s 不支持写入 workflow", node.Provider)
	}
	if err := writer.SaveWorkflow(ctx, node, fileName, body, overwrite); err != nil {
		return node, err
	}
	return node, nil
}

func (s *Scheduler) Cancel(ctx context.Context, id string) error {
	job, err := s.store.GetJob(ctx, id)
	if err != nil {
		return err
	}
	if job.Status == model.JobQueued {
		err := s.store.CancelQueued(ctx, id)
		if errors.Is(err, store.ErrNotFound) {
			// A dispatcher may have claimed the row after our snapshot.
			return s.Cancel(ctx, id)
		}
		return err
	}
	if job.Status != model.JobRunning {
		return nil
	}
	if job.RemoteJobID != "" && job.Error != "" {
		// The worker is already cancelling a failed submission. Do not replace
		// its failure with a user cancellation or interrupt the instance twice.
		return nil
	}
	s.mu.Lock()
	active, hasWorker := s.active[id]
	s.mu.Unlock()
	if hasWorker {
		defer active.cancel(errUserCancelled)
	}
	if job.RemoteJobID == "" {
		return s.cancelUnconfirmed(job, "取消时无法确认远端是否已接受任务")
	}
	node, getErr := s.store.GetNode(ctx, job.NodeID)
	implementation, providerErr := s.providers.Get(job.Provider)
	if getErr != nil || providerErr != nil {
		return s.cancelUnconfirmed(job, "无法访问原执行节点，远端取消未确认")
	}
	cancelContext, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	cancelErr := implementation.Cancel(cancelContext, node, job.RemoteJobID)
	cancel()
	if cancelErr != nil {
		return s.cancelUnconfirmed(job, "远端取消失败: "+cancelErr.Error())
	}
	if err := s.store.FinishJob(ctx, id, model.JobCancelled, ""); err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	return nil
}

func (s *Scheduler) cancelUnconfirmed(job model.Job, message string) error {
	if err := s.quarantineJob(job, model.JobCancelled, message); err != nil {
		return err
	}
	return ErrCancellationUnconfirmed
}

func (s *Scheduler) execute(ctx context.Context, job model.Job, node model.Node, pipeline model.Pipeline) {
	implementation, err := s.providers.Get(job.Provider)
	if err != nil {
		s.finishLocal(job, "Provider 不可用，尚未提交远端: "+err.Error())
		return
	}
	remoteJobID := job.RemoteJobID
	if remoteJobID != "" && job.Error != "" {
		// Restart during cleanup: a successful history can contain partial outputs.
		s.handleExecutionError(ctx, job, node, implementation, remoteJobID, errors.New(job.Error))
		return
	}
	if remoteJobID == "" {
		current, err := s.store.GetJob(ctx, job.ID)
		if err != nil || current.Status != model.JobRunning {
			return
		}
		remoteJobID, err = s.submitJob(ctx, implementation, node, pipeline, current)
		if remoteJobID != "" {
			message := ""
			if err != nil {
				message = err.Error()
			}
			// Persist even if shutdown or the job deadline raced the response.
			if saveErr := s.store.RecordSubmission(context.WithoutCancel(ctx), job.ID, remoteJobID, message); saveErr != nil {
				err = errors.Join(err, fmt.Errorf("保存远端任务编号失败: %w", saveErr))
			}
		} else if err == nil {
			err = errors.New("提交响应缺少远端任务编号")
		}
		if err != nil {
			s.handleExecutionError(ctx, job, node, implementation, remoteJobID, err)
			return
		}
	}
	artifacts, err := implementation.Wait(ctx, node, remoteJobID)
	if err != nil {
		s.handleExecutionError(ctx, job, node, implementation, remoteJobID, err)
		return
	}
	title := jobArtifactTitle(job)
	for index, remoteArtifact := range artifacts {
		displayName := artifactName(title, remoteArtifact, index, len(artifacts))
		if err := s.saveArtifact(ctx, implementation, node, job.ID, remoteArtifact, displayName); err != nil {
			s.logger.Error("save artifact", "job_id", job.ID, "error", err)
			if cause := context.Cause(ctx); !errors.Is(cause, errServerStopped) && !errors.Is(cause, errUserCancelled) {
				s.finishLocal(job, "远端已完成，但保存产物失败: "+err.Error())
			}
			return
		}
	}
	if err := s.store.FinishJob(ctx, job.ID, model.JobSucceeded, ""); err != nil {
		s.logger.Error("mark job succeeded", "job_id", job.ID, "error", err)
	} else {
		s.logger.Info("job succeeded", "job_id", job.ID, "node_id", node.ID)
	}
}

func (s *Scheduler) handleExecutionError(ctx context.Context, job model.Job, node model.Node, implementation provider.Provider, remoteJobID string, executionErr error) {
	cause := context.Cause(ctx)
	if errors.Is(cause, errServerStopped) || errors.Is(cause, errUserCancelled) {
		return
	}
	message := executionErr.Error()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		message = "任务超时: " + message
	}
	if remoteJobID == "" {
		if provider.IsRetryable(executionErr) && job.Attempt < job.MaxAttempts {
			if err := s.store.RequeueJob(context.Background(), job.ID, message); err == nil || errors.Is(err, store.ErrNotFound) {
				return
			}
		}
		if provider.IsSafe(executionErr) || provider.IsRetryable(executionErr) {
			s.finishLocal(job, message)
			return
		}
		if err := s.quarantineJob(job, model.JobFailed, message); err != nil {
			s.logger.Error("quarantine uncertain submission", "job_id", job.ID, "error", err)
		}
		return
	}
	if provider.IsRemoteStatus(executionErr) {
		s.finishLocal(job, message)
		return
	}
	cancelContext, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	cancelErr := implementation.Cancel(cancelContext, node, remoteJobID)
	cancel()
	if cancelErr != nil {
		message += "; 远端取消失败: " + cancelErr.Error()
		if err := s.quarantineJob(job, model.JobFailed, message); err != nil {
			s.logger.Error("quarantine failed remote job", "job_id", job.ID, "error", err)
		}
		return
	}
	s.finishLocal(job, message)
}

func (s *Scheduler) finishLocal(job model.Job, message string) {
	if err := s.store.FinishJob(context.Background(), job.ID, model.JobFailed, message); err != nil && !errors.Is(err, store.ErrNotFound) {
		s.logger.Error("mark job failed", "job_id", job.ID, "error", err)
	}
}

func (s *Scheduler) quarantineJob(job model.Job, status model.JobStatus, message string) error {
	reason := fmt.Sprintf("任务 %s 的远端 GPU 状态未确认；请检查该主机所有生成服务，确认空闲后解锁", job.ID)
	if err := s.store.BlockHost(context.Background(), job.HostID, job.ID, reason); err != nil {
		// Keep the running row as a host lock if quarantine persistence fails.
		return err
	}
	message += "；主机已锁定，确认 GPU 空闲后可手动解锁"
	if err := s.store.FinishJob(context.Background(), job.ID, status, message); err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	return nil
}

func (s *Scheduler) saveArtifact(ctx context.Context, implementation provider.Provider, node model.Node, jobID string, remote provider.RemoteArtifact, displayName string) error {
	hash := sha256.Sum256([]byte(jobID + "\x00" + remote.Reference))
	artifactID := "artifact_" + hex.EncodeToString(hash[:16])
	if existing, err := s.store.GetArtifact(ctx, artifactID); err == nil {
		if _, fileErr := os.Stat(existing.StoragePath); fileErr == nil {
			return nil
		}
		if deleteErr := s.store.DeleteArtifact(ctx, artifactID); deleteErr != nil {
			return deleteErr
		}
	} else if !errors.Is(err, store.ErrNotFound) {
		return err
	}
	jobDir := filepath.Join(s.dataDir, "jobs", jobID)
	if err := os.MkdirAll(jobDir, 0o750); err != nil {
		return err
	}
	temporary, err := os.CreateTemp(jobDir, ".download-*")
	if err != nil {
		return err
	}
	temporaryPath := temporary.Name()
	defer os.Remove(temporaryPath)
	downloadErr := implementation.Download(ctx, node, remote, temporary)
	closeErr := temporary.Close()
	if downloadErr != nil {
		return downloadErr
	}
	if closeErr != nil {
		return closeErr
	}
	name := filepath.Base(remote.Name)
	if displayName != "" {
		name = displayName
	}
	if name == "." || name == "" {
		name = "artifact"
	}
	artifact := model.Artifact{
		ID: artifactID, JobID: jobID, Name: name, MediaType: remote.MediaType, CreatedAt: time.Now(),
	}
	finalPath := filepath.Join(jobDir, artifact.ID+filepath.Ext(name))
	if err := os.Remove(finalPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.Rename(temporaryPath, finalPath); err != nil {
		return err
	}
	info, err := os.Stat(finalPath)
	if err != nil {
		return err
	}
	artifact.Size = info.Size()
	if err := s.store.CreateArtifact(ctx, artifact, finalPath); err != nil {
		_ = os.Remove(finalPath)
		return err
	}
	return nil
}

// jobArtifactTitle 读取任务 input 里的 title。title 只用于 Mahoujin 的展示和下载文件名，
// 不参与 Provider 请求；没有 title 时保留 Provider 给出的原始产物名。
func jobArtifactTitle(job model.Job) string {
	if len(job.Input) == 0 {
		return ""
	}
	var input struct {
		Title string `json:"title"`
	}
	if err := json.Unmarshal(job.Input, &input); err != nil {
		return ""
	}
	return safeFileName(input.Title)
}

func artifactName(title string, remote provider.RemoteArtifact, index, total int) string {
	if title == "" {
		return ""
	}
	extension := filepath.Ext(filepath.Base(remote.Name))
	if total > 1 {
		return fmt.Sprintf("%s-%02d%s", title, index+1, extension)
	}
	return title + extension
}

// safeFileName 去掉路径分隔符和 Windows 不允许的字符，并限制长度，避免 title 破坏下载文件名。
func safeFileName(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	const maxRunes = 80
	var builder strings.Builder
	written := 0
	for _, character := range value {
		if written >= maxRunes {
			break
		}
		if character < 0x20 || character == 0x7f {
			continue
		}
		if strings.ContainsRune(`<>:"/\|?*`, character) {
			character = '-'
		}
		builder.WriteRune(character)
		written++
	}
	name := strings.TrimSpace(builder.String())
	return strings.TrimRight(name, ". ")
}
