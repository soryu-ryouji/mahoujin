package scheduler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"mahoujin/server/internal/ids"
	"mahoujin/server/internal/jobfiles"
	"mahoujin/server/internal/store"
)

type CleanupResult struct {
	Jobs           int   `json:"jobs"`
	Artifacts      int   `json:"artifacts"`
	InputFiles     int   `json:"inputFiles"`
	ReclaimedBytes int64 `json:"reclaimedBytes"`
}

// LockJobSubmission keeps referenced input files alive from validation through
// Enqueue. History cleanup takes the write side of the same lock.
func (s *Scheduler) LockJobSubmission() func() {
	s.historyMu.RLock()
	return s.historyMu.RUnlock
}

func (s *Scheduler) SetHistoryRetentionDays(days int) {
	s.historyRetention = time.Duration(days) * 24 * time.Hour
}

func (s *Scheduler) DeleteJob(ctx context.Context, id string) (CleanupResult, error) {
	s.historyMu.Lock()
	defer s.historyMu.Unlock()
	candidate, err := s.store.JobCleanup(ctx, id)
	if err != nil {
		return CleanupResult{}, err
	}
	return s.deleteJobCandidates(ctx, []store.JobCleanup{candidate})
}

func (s *Scheduler) PruneJobs(ctx context.Context, cutoff time.Time, limit int) (CleanupResult, error) {
	s.historyMu.Lock()
	defer s.historyMu.Unlock()
	candidates, err := s.store.JobCleanupCandidates(ctx, cutoff, limit)
	if err != nil {
		return CleanupResult{}, err
	}
	return s.deleteJobCandidates(ctx, candidates)
}

const cleanupManifestName = "manifest.json"

type cleanupManifest struct {
	Jobs  []string `json:"jobs"`
	Files []string `json:"files"`
}

type stagedCleanupFile struct {
	original string
	staged   string
}

func (s *Scheduler) deleteJobCandidates(ctx context.Context, candidates []store.JobCleanup) (result CleanupResult, returnErr error) {
	if len(candidates) == 0 {
		return result, nil
	}
	jobIDs := make([]string, 0, len(candidates))
	deletedReferences := map[string]struct{}{}
	for _, candidate := range candidates {
		if !candidate.Job.Status.Terminal() {
			return CleanupResult{}, fmt.Errorf("%w: %s", store.ErrJobActive, candidate.Job.ID)
		}
		if candidate.Job.SlotHeld {
			return CleanupResult{}, fmt.Errorf("%w: %s", store.ErrJobSlotHeld, candidate.Job.ID)
		}
		jobIDs = append(jobIDs, candidate.Job.ID)
		result.Artifacts += len(candidate.Artifacts)
		for _, artifact := range candidate.Artifacts {
			if err := s.validateArtifactPath(candidate.Job.ID, artifact.StoragePath); err != nil {
				return CleanupResult{}, err
			}
			result.ReclaimedBytes += artifact.Artifact.Size
		}
		collectJobFileReferences(candidate.Job.Input, deletedReferences)
	}
	remainingReferences, err := s.store.RemainingJobFiles(ctx, jobIDs)
	if err != nil {
		return CleanupResult{}, err
	}

	originalPaths := make([]string, 0, len(jobIDs)+len(deletedReferences)*2)
	inputContentPaths := map[string]bool{}
	for _, jobID := range jobIDs {
		originalPaths = append(originalPaths, filepath.Join(s.dataDir, "jobs", jobID))
	}
	for reference := range deletedReferences {
		if _, retained := remainingReferences[reference]; retained {
			continue
		}
		id, ok := strings.CutPrefix(reference, "file:")
		if !ok || !jobfiles.ValidID(id) {
			continue
		}
		path := jobfiles.Path(s.dataDir, id)
		originalPaths = append(originalPaths, path, path+".json")
		inputContentPaths[path] = true
	}
	batchDir := filepath.Join(s.dataDir, ".cleanup", ids.New("history"))
	manifest := cleanupManifest{Jobs: jobIDs, Files: make([]string, 0, len(originalPaths))}
	for _, original := range originalPaths {
		relative, err := filepath.Rel(s.dataDir, original)
		if err != nil {
			return CleanupResult{}, err
		}
		manifest.Files = append(manifest.Files, relative)
	}
	entries, err := s.cleanupEntries(batchDir, manifest)
	if err != nil {
		return CleanupResult{}, err
	}
	if err := os.MkdirAll(filepath.Dir(batchDir), 0o700); err != nil {
		return CleanupResult{}, err
	}
	if err := os.Mkdir(batchDir, 0o700); err != nil {
		return CleanupResult{}, err
	}
	if err := writeCleanupManifest(batchDir, manifest); err != nil {
		_ = os.RemoveAll(batchDir)
		return CleanupResult{}, err
	}
	staged := []stagedCleanupFile{}
	committed := false
	defer func() {
		if committed {
			return
		}
		if err := restoreCleanupFiles(staged); err != nil {
			returnErr = errors.Join(returnErr, fmt.Errorf("恢复待删除文件失败: %w", err))
			return
		}
		if err := finishCleanupBatch(batchDir); err != nil {
			s.logger.Warn("移除空的历史暂存目录失败", "path", batchDir, "error", err)
		}
	}()
	for _, entry := range entries {
		info, err := os.Lstat(entry.original)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return CleanupResult{}, err
		}
		if err := os.Rename(entry.original, entry.staged); err != nil {
			return CleanupResult{}, fmt.Errorf("暂存历史文件 %s 失败: %w", entry.original, err)
		}
		staged = append(staged, entry)
		if info.Mode().IsRegular() && inputContentPaths[entry.original] {
			result.InputFiles++
			result.ReclaimedBytes += info.Size()
		}
	}

	if err := s.store.DeleteJobs(ctx, jobIDs); err != nil {
		return CleanupResult{}, err
	}
	committed = true
	result.Jobs = len(jobIDs)
	if err := discardCleanupBatch(batchDir, entries); err != nil {
		s.logger.Warn("清除已提交的历史暂存文件失败", "path", batchDir, "error", err)
	}
	return result, nil
}

func writeCleanupManifest(batchDir string, manifest cleanupManifest) error {
	encoded, err := json.Marshal(manifest)
	if err != nil {
		return err
	}
	temporary := filepath.Join(batchDir, cleanupManifestName+".tmp")
	file, err := os.OpenFile(temporary, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, writeErr := file.Write(encoded)
	syncErr := file.Sync()
	closeErr := file.Close()
	if err := errors.Join(writeErr, syncErr, closeErr); err != nil {
		return err
	}
	return os.Rename(temporary, filepath.Join(batchDir, cleanupManifestName))
}

func restoreCleanupFiles(entries []stagedCleanupFile) error {
	var errs []error
	for index := len(entries) - 1; index >= 0; index-- {
		entry := entries[index]
		if _, err := os.Lstat(entry.staged); errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			errs = append(errs, err)
			continue
		}
		if _, err := os.Lstat(entry.original); err == nil {
			errs = append(errs, fmt.Errorf("原路径已存在，无法恢复 %s", entry.original))
			continue
		} else if !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
			continue
		}
		if err := os.MkdirAll(filepath.Dir(entry.original), 0o750); err != nil {
			errs = append(errs, err)
			continue
		}
		if err := os.Rename(entry.staged, entry.original); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func finishCleanupBatch(batchDir string) error {
	if err := os.Remove(filepath.Join(batchDir, cleanupManifestName)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.Remove(batchDir); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func discardCleanupBatch(batchDir string, entries []stagedCleanupFile) error {
	for _, entry := range entries {
		if err := os.RemoveAll(entry.staged); err != nil {
			return err
		}
	}
	return finishCleanupBatch(batchDir)
}

// RecoverHistoryCleanup resolves batches interrupted by a process crash. The
// SQLite transaction is authoritative: existing jobs need their files back;
// absent jobs mean the deletion committed and staged files can be discarded.
func (s *Scheduler) RecoverHistoryCleanup(ctx context.Context) error {
	s.historyMu.Lock()
	defer s.historyMu.Unlock()
	root := filepath.Join(s.dataDir, ".cleanup")
	batches, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, batch := range batches {
		if !batch.IsDir() {
			return fmt.Errorf("历史清理暂存区包含未知文件: %s", filepath.Join(root, batch.Name()))
		}
		batchDir := filepath.Join(root, batch.Name())
		encoded, err := os.ReadFile(filepath.Join(batchDir, cleanupManifestName))
		if errors.Is(err, os.ErrNotExist) {
			if err := removeIncompleteCleanupBatch(batchDir); err != nil {
				return err
			}
			continue
		}
		if err != nil {
			return err
		}
		var manifest cleanupManifest
		if err := json.Unmarshal(encoded, &manifest); err != nil {
			return fmt.Errorf("读取历史清理 manifest 失败: %w", err)
		}
		entries, err := s.cleanupEntries(batchDir, manifest)
		if err != nil {
			return err
		}
		present := 0
		for _, id := range manifest.Jobs {
			if _, err := s.store.GetJob(ctx, id); err == nil {
				present++
			} else if !errors.Is(err, store.ErrNotFound) {
				return err
			}
		}
		switch {
		case present == 0:
			if err := discardCleanupBatch(batchDir, entries); err != nil {
				return err
			}
		case present == len(manifest.Jobs):
			if err := restoreCleanupFiles(entries); err != nil {
				return err
			}
			if err := finishCleanupBatch(batchDir); err != nil {
				return err
			}
		default:
			return fmt.Errorf("历史清理批次 %s 的任务事务状态不完整", batch.Name())
		}
	}
	return nil
}

func removeIncompleteCleanupBatch(batchDir string) error {
	entries, err := os.ReadDir(batchDir)
	if err != nil {
		return err
	}
	if len(entries) == 1 && entries[0].Name() == cleanupManifestName+".tmp" {
		if err := os.Remove(filepath.Join(batchDir, entries[0].Name())); err != nil {
			return err
		}
		entries = nil
	}
	if len(entries) != 0 {
		return fmt.Errorf("历史清理批次缺少 manifest: %s", batchDir)
	}
	return os.Remove(batchDir)
}

func (s *Scheduler) cleanupEntries(batchDir string, manifest cleanupManifest) ([]stagedCleanupFile, error) {
	if len(manifest.Jobs) == 0 {
		return nil, errors.New("历史清理 manifest 没有任务 ID")
	}
	jobDirectories := map[string]bool{}
	for _, id := range manifest.Jobs {
		if !validJobPathElement(id) {
			return nil, fmt.Errorf("非法的任务 ID: %s", id)
		}
		jobDirectories[filepath.Join(s.dataDir, "jobs", id)] = true
	}
	entries := make([]stagedCleanupFile, 0, len(manifest.Files))
	for index, relative := range manifest.Files {
		clean := filepath.Clean(relative)
		if relative == "" || filepath.IsAbs(relative) || clean != relative || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
			return nil, fmt.Errorf("历史清理 manifest 包含非法路径: %s", relative)
		}
		original := filepath.Join(s.dataDir, clean)
		allowed := jobDirectories[original]
		if !allowed && filepath.Dir(original) == filepath.Join(s.dataDir, "job-files") {
			name := filepath.Base(original)
			id := strings.TrimSuffix(name, ".json")
			allowed = jobfiles.ValidID(id) && (name == id || name == id+".json")
		}
		if !allowed {
			return nil, fmt.Errorf("历史清理 manifest 路径超出允许范围: %s", relative)
		}
		entries = append(entries, stagedCleanupFile{original: original, staged: filepath.Join(batchDir, fmt.Sprintf("file-%06d", index))})
	}
	return entries, nil
}

func validJobPathElement(id string) bool {
	return id != "" && id != "." && id != ".." && filepath.Base(id) == id && !strings.ContainsAny(id, `/\\`)
}

func (s *Scheduler) validateArtifactPath(jobID, storagePath string) error {
	if !validJobPathElement(jobID) {
		return fmt.Errorf("非法的任务 ID: %s", jobID)
	}
	jobDir := filepath.Join(s.dataDir, "jobs", jobID)
	relative, err := filepath.Rel(jobDir, filepath.Clean(storagePath))
	if err != nil || relative == "." || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) || filepath.IsAbs(relative) {
		return fmt.Errorf("任务 %s 的产物路径超出数据目录，拒绝删除", jobID)
	}
	return nil
}

func collectJobFileReferences(input json.RawMessage, references map[string]struct{}) {
	var value any
	decoder := json.NewDecoder(strings.NewReader(string(input)))
	if err := decoder.Decode(&value); err != nil {
		return
	}
	var walk func(any)
	walk = func(current any) {
		switch typed := current.(type) {
		case map[string]any:
			for _, child := range typed {
				walk(child)
			}
		case []any:
			for _, child := range typed {
				walk(child)
			}
		case string:
			if strings.HasPrefix(typed, "file:") {
				references[typed] = struct{}{}
			}
		}
	}
	walk(value)
}
