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
var ErrCancellationUnconfirmed = errors.New("remote cancellation unconfirmed; capacity held")

type activeJob struct {
	cancel   func(error)
	progress model.JobProgress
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
	historyRetention   time.Duration
	mu                 sync.Mutex
	historyMu          sync.RWMutex
	active             map[string]activeJob
	workers            sync.WaitGroup
	thumbnailQueue     chan store.StoredArtifact
	thumbnailSlots     chan struct{}
	thumbnailLocks     [64]sync.Mutex
}

func New(storage *store.Store, providers *provider.Registry, dataDir string, logger *slog.Logger) *Scheduler {
	if logger == nil {
		logger = slog.Default()
	}
	return &Scheduler{
		store: storage, providers: providers, dataDir: dataDir, logger: logger,
		interval: 300 * time.Millisecond, probeEvery: 10 * time.Second, clientOfflineAfter: 30 * time.Second,
		jobTimeout: 30 * time.Minute, active: make(map[string]activeJob),
		thumbnailQueue: make(chan store.StoredArtifact, 64), thumbnailSlots: make(chan struct{}, 2),
	}
}

// DataDir 返回 Server 的数据目录；任务输入文件也存放在这里。
func (s *Scheduler) DataDir() string {
	return s.dataDir
}

func (s *Scheduler) Providers() *provider.Registry { return s.providers }

func (s *Scheduler) Run(ctx context.Context) error {
	if err := s.store.FailOrphanedSubmissions(ctx); err != nil {
		return fmt.Errorf("recover submitted jobs: %w", err)
	}
	s.workers.Add(1)
	go s.warmThumbnails(ctx)
	s.reconcileRunning(ctx)
	s.probeAll(ctx)
	s.dispatch(ctx)
	dispatchTicker := time.NewTicker(s.interval)
	probeTicker := time.NewTicker(s.probeEvery)
	historyTicker := time.NewTicker(time.Hour)
	defer dispatchTicker.Stop()
	defer probeTicker.Stop()
	defer historyTicker.Stop()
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
		case <-historyTicker.C:
			if s.historyRetention <= 0 {
				continue
			}
			result, err := s.PruneJobs(ctx, time.Now().Add(-s.historyRetention), 500)
			if err != nil && !errors.Is(err, context.Canceled) {
				s.logger.Error("自动清理任务历史失败", "error", err)
			} else if result.Jobs > 0 {
				s.logger.Info("已自动清理过期任务历史", "jobs", result.Jobs, "artifacts", result.Artifacts, "input_files", result.InputFiles, "reclaimed_bytes", result.ReclaimedBytes)
			}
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
		s.logger.Error("读取待恢复任务失败", "error", err)
		return
	}
	for _, job := range jobs {
		if s.isActive(job.ID) {
			continue
		}
		if job.RemoteJobID == "" {
			if err := s.quarantineJob(job, model.JobFailed, "提交结果未确认，远端任务状态未知"); err != nil {
				s.logger.Error("隔离未确认任务失败", "job_id", job.ID, "error", err)
			}
			continue
		}
		node, err := s.store.GetNode(ctx, job.NodeID)
		if err != nil {
			s.logger.Error("恢复任务时找不到执行资源", "job_id", job.ID, "error", err)
			continue
		}
		// Already submitted: neither cancellation nor collection needs the current workflow.
		s.start(job, node, model.Pipeline{})
	}
}

func (s *Scheduler) dispatch(ctx context.Context) {
	s.reconcileRunning(ctx)
	jobs, err := s.store.Queued(ctx)
	if err != nil {
		s.logger.Error("读取任务队列失败", "error", err)
		return
	}

	if len(jobs) == 0 {
		return
	}
	nodes, err := s.store.ListNodes(ctx)
	if err != nil {
		s.logger.Error("读取调度资源失败", "error", err)
		return
	}
	running, err := s.store.ListRunningJobs(ctx)
	if err != nil {
		s.logger.Error("读取执行中任务失败", "error", err)
		return
	}
	busyHosts := make(map[string]bool, len(running))
	usage := map[string]int{}
	for _, job := range running {
		if job.HostID != "" {
			busyHosts[job.HostID] = true
		}
	}
	for _, node := range nodes {
		usage[node.ID] = node.InUse
		if node.Blocked && node.HostID != "" {
			busyHosts[node.HostID] = true
		}
	}
	for _, job := range jobs {
		if s.isActive(job.ID) {
			continue
		}
		node, ok := chooseNode(nodes, job, busyHosts, usage)
		if !ok {
			continue
		}
		claimed, err := s.store.ClaimJob(ctx, job.ID, node, job.Pipeline, time.Now())
		if err != nil {
			s.logger.Error("分配任务失败", "job_id", job.ID, "node_id", node.ID, "error", err)
			continue
		}
		if !claimed {
			continue
		}
		if node.HostID != "" {
			busyHosts[node.HostID] = true
		}
		usage[node.ID]++
		claimedJob, err := s.store.GetJob(ctx, job.ID)
		if err != nil {
			s.logger.Error("读取已分配任务失败", "job_id", job.ID, "error", err)
			if _, requeueErr := s.store.GetJob(context.Background(), job.ID); requeueErr == nil {
				_ = s.store.RequeueJob(context.Background(), job.ID, "认领后读取任务失败，尚未提交远端")
			}
			continue
		}
		pipeline, err := s.store.GetRevision(ctx, claimedJob.PipelineRevision)
		if err != nil {
			_ = s.store.FinishJob(context.Background(), job.ID, model.JobFailed, "管线快照读取失败，尚未提交远端")
			continue
		}
		s.start(claimedJob, node, pipeline)
	}
}

func chooseNode(nodes []model.Node, job model.Job, busyHosts map[string]bool, usage map[string]int) (model.Node, bool) {
	candidates := []model.Node{}
	for _, node := range nodes {
		if !model.Supports(node, job.Provider, job.Pipeline, job.Kind, job.NeedsUpload) ||
			node.Blocked || node.Health != model.HealthOnline || busyHosts[node.HostID] || usage[node.ID] >= node.Capacity {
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
		s.logger.Error("清理离线资源失败", "error", err)
	} else if removed > 0 {
		s.logger.Info("已移除心跳过期的资源", "count", removed)
	}
	nodes, err := s.store.ListNodes(ctx)
	if err != nil {
		s.logger.Error("读取健康检查列表失败", "error", err)
		return
	}
	var checks sync.WaitGroup
	for _, node := range nodes {

		checks.Add(1)
		go func() {
			defer checks.Done()
			if err := s.CheckNode(ctx, node.ID); err != nil && !errors.Is(err, context.Canceled) {
				s.logger.Debug("资源探测失败", "node_id", node.ID, "error", err)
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
	if updateErr := s.store.UpdateNodeHealth(ctx, id, node.Provider, node.BaseURL, node.Binding, health, message, time.Now()); updateErr != nil {
		return updateErr
	}
	if node.Enabled && node.Health != health {
		log := s.logger.With("client_id", node.ClientID, "resource_id", node.ResourceID, "provider", node.Provider)
		if err != nil {
			log.Warn("资源离线", "error", err)
		} else {
			log.Info("资源就绪")
		}
	}
	return err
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
		if err == nil {
			s.logger.Info("已取消排队任务", "job_id", job.ID, "pipeline", job.Pipeline)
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
	cancelErr := implementation.Cancel(provider.WithJobID(cancelContext, job.ID), node, job.RemoteJobID)
	cancel()
	if cancelErr != nil {
		return s.cancelUnconfirmed(job, "远端取消失败: "+cancelErr.Error())
	}
	if err := s.store.FinishJob(ctx, id, model.JobCancelled, ""); err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			return err
		}
	} else {
		s.logger.Info("任务已取消", "job_id", job.ID, "pipeline", job.Pipeline, "resource_id", node.ResourceID)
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
	ctx = provider.WithJobID(ctx, job.ID)
	log := s.logger.With("job_id", job.ID, "pipeline", job.Pipeline)
	if job.RemoteJobID == "" {
		fields := []any{"client_id", node.ClientID, "resource_id", node.ResourceID, "attempt", job.Attempt}
		if job.Attempt == 1 {
			fields = append(fields, "queue_ms", time.Since(job.CreatedAt).Milliseconds())
		}
		log.Info("任务已分配", fields...)
	} else {
		log.Info("恢复执行跟踪", "client_id", node.ClientID, "resource_id", node.ResourceID)
	}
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
		s.setProgress(job.ID, model.JobProgress{Stage: "submitting"})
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
	log.Debug("等待上游结果", "remote_id", remoteJobID)
	artifacts, err := implementation.Wait(s.observeWait(ctx, job.ID, pipeline), node, remoteJobID)
	if err != nil {
		s.handleExecutionError(ctx, job, node, implementation, remoteJobID, err)
		return
	}
	s.setProgress(job.ID, model.JobProgress{Stage: "saving"})
	if pipeline.Revision == "" {
		pipeline, err = s.store.GetRevision(ctx, job.PipelineRevision)
		if err != nil {
			s.finishLocal(job, "无法读取原始产物契约")
			return
		}
	}
	for _, out := range pipeline.Outputs {
		if !slices.ContainsFunc(artifacts, func(a provider.RemoteArtifact) bool { return a.MediaType == out.MediaType }) {
			s.finishLocal(job, "缺少管线要求的产物: "+out.MediaType)
			return
		}
	}
	title := jobArtifactTitle(job)
	for index, remoteArtifact := range artifacts {
		displayName := artifactName(title, remoteArtifact, index, len(artifacts))
		if err := s.saveArtifact(ctx, implementation, node, job.ID, remoteArtifact, displayName); err != nil {
			if cause := context.Cause(ctx); !errors.Is(cause, errServerStopped) && !errors.Is(cause, errUserCancelled) {
				s.finishLocal(job, "远端已完成，但保存产物失败: "+err.Error())
			}
			return
		}
	}
	if err := s.store.FinishJob(ctx, job.ID, model.JobSucceeded, ""); err != nil {
		s.logger.Error("保存任务完成状态失败", "job_id", job.ID, "error", err)
	} else {
		log.Info("任务完成", "artifacts", len(artifacts), "elapsed_ms", time.Since(job.CreatedAt).Milliseconds())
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
			if err := s.store.RequeueJob(context.Background(), job.ID, message); err == nil {
				s.logger.Warn("任务重新排队", "job_id", job.ID, "pipeline", job.Pipeline, "attempt", job.Attempt, "error", message)
				return
			} else if errors.Is(err, store.ErrNotFound) {
				return
			}
		}
		if provider.IsSafe(executionErr) || provider.IsRetryable(executionErr) {
			s.finishLocal(job, message)
			return
		}
		if err := s.quarantineJob(job, model.JobFailed, message); err != nil {
			s.logger.Error("隔离未确认的提交失败", "job_id", job.ID, "error", err)
		}
		return
	}
	if provider.IsRemoteStatus(executionErr) {
		s.finishLocal(job, message)
		return
	}
	cancelContext, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	cancelErr := implementation.Cancel(provider.WithJobID(cancelContext, job.ID), node, remoteJobID)
	cancel()
	if cancelErr != nil {
		message += "; 远端取消失败: " + cancelErr.Error()
		if err := s.quarantineJob(job, model.JobFailed, message); err != nil {
			s.logger.Error("隔离上游任务失败", "job_id", job.ID, "error", err)
		}
		return
	}
	s.finishLocal(job, message)
}

func (s *Scheduler) finishLocal(job model.Job, message string) {
	if err := s.store.FinishJob(context.Background(), job.ID, model.JobFailed, message); err == nil {
		s.logger.Error("任务失败", "job_id", job.ID, "pipeline", job.Pipeline, "elapsed_ms", time.Since(job.CreatedAt).Milliseconds(), "error", message)
	} else if !errors.Is(err, store.ErrNotFound) {
		s.logger.Error("保存任务失败状态时出错", "job_id", job.ID, "error", err)
	}
}

func (s *Scheduler) quarantineJob(job model.Job, status model.JobStatus, message string) error {
	if job.HostID == "" {
		err := s.store.HoldSlot(context.Background(), job.ID, status, message+"；远端状态未确认，保留该任务的并发名额")
		if err == nil {
			s.logger.Error("上游状态未确认，已保留槽位", "job_id", job.ID, "pipeline", job.Pipeline, "node_id", job.NodeID, "error", message)
		}
		return err
	}
	reason := fmt.Sprintf("任务 %s 的远端 GPU 状态未确认；请检查该主机所有生成服务，确认空闲后解锁", job.ID)
	if err := s.store.BlockHost(context.Background(), job.HostID, job.ID, reason); err != nil {
		// Keep the running row as a host lock if quarantine persistence fails.
		return err
	}
	s.logger.Error("上游状态未确认，已锁定主机", "job_id", job.ID, "pipeline", job.Pipeline, "host_id", job.HostID, "error", message)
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
		if s.validArtifactEntry(existing.StoragePath, artifactID) {
			if err := removeThumbnails(existing.StoragePath); err != nil {
				s.logger.Warn("清除旧图片预览失败", "id", artifactID, "error", err)
			}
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
	if strings.HasPrefix(artifact.MediaType, "image/") {
		select {
		case s.thumbnailQueue <- store.StoredArtifact{Artifact: artifact, StoragePath: finalPath}:
		default: // A busy queue never holds a generation worker. The first view fills the cache.
		}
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
