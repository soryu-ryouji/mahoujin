package api

import (
	"errors"
	"net/http"
	"time"

	"mahoujin/server/internal/scheduler"
	"mahoujin/server/internal/store"
)

func (a *API) handleDeleteJob(writer http.ResponseWriter, request *http.Request) {
	if a.scheduler == nil {
		writeError(writer, http.StatusServiceUnavailable, "cleanup_unavailable", "任务清理服务不可用")
		return
	}
	id := request.PathValue("id")
	result, err := a.scheduler.DeleteJob(request.Context(), id)
	if err != nil {
		a.handleJobCleanupError(writer, err)
		return
	}
	a.logger.Info("任务历史已删除", "job_id", id, "artifacts", result.Artifacts, "input_files", result.InputFiles, "reclaimed_bytes", result.ReclaimedBytes)
	writer.WriteHeader(http.StatusNoContent)
}

// Separate routes keep artifact-only cleanup from ever defaulting to deleting
// job records, even if a caller omits a field or sends an empty selection.
func (a *API) handleBatchDelete(artifactsOnly bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if a.scheduler == nil {
			writeError(w, http.StatusServiceUnavailable, "cleanup_unavailable", "任务清理服务不可用")
			return
		}
		var input struct {
			IDs []string `json:"ids"`
		}
		if err := decodeJSON(w, r, &input); err != nil {
			a.handleError(w, err)
			return
		}
		if len(input.IDs) < 1 || len(input.IDs) > 500 {
			a.handleError(w, invalid("每批请选择 1–500 项"))
			return
		}
		seen := make(map[string]bool, len(input.IDs))
		for _, id := range input.IDs {
			if !namePattern.MatchString(id) || seen[id] {
				a.handleError(w, invalid("选择中包含无效或重复的 ID"))
				return
			}
			seen[id] = true
		}
		if err := a.store.RequireOwnership(r.Context(), currentUser(r.Context()), input.IDs, artifactsOnly); err != nil {
			a.handleError(w, err)
			return
		}
		var result scheduler.CleanupResult
		var err error
		if artifactsOnly {
			result, err = a.scheduler.DeleteArtifacts(r.Context(), input.IDs)
		} else {
			result, err = a.scheduler.DeleteJobs(r.Context(), input.IDs)
		}
		if err != nil {
			a.handleJobCleanupError(w, err)
			return
		}
		a.logger.Info("已删除所选历史", "jobs", result.Jobs, "artifacts", result.Artifacts, "input_files", result.InputFiles, "reclaimed_bytes", result.ReclaimedBytes)
		writeJSON(w, http.StatusOK, result)
	}
}

func (a *API) handlePruneJobs(writer http.ResponseWriter, request *http.Request) {
	if a.scheduler == nil {
		writeError(writer, http.StatusServiceUnavailable, "cleanup_unavailable", "任务清理服务不可用")
		return
	}
	var input struct {
		OlderThanDays int `json:"olderThanDays"`
		Limit         int `json:"limit"`
	}
	if err := decodeJSON(writer, request, &input); err != nil {
		a.handleError(writer, err)
		return
	}
	if input.OlderThanDays < 1 || input.OlderThanDays > 36500 {
		writeError(writer, http.StatusBadRequest, "validation", "olderThanDays 必须在 1-36500 之间")
		return
	}
	if input.Limit == 0 {
		input.Limit = 500
	}
	if input.Limit < 1 || input.Limit > 1000 {
		writeError(writer, http.StatusBadRequest, "validation", "limit 必须在 1-1000 之间")
		return
	}
	cutoff := time.Now().Add(-time.Duration(input.OlderThanDays) * 24 * time.Hour)
	result, err := a.scheduler.PruneJobs(request.Context(), cutoff, input.Limit)
	if err != nil {
		a.handleJobCleanupError(writer, err)
		return
	}
	if result.Jobs > 0 {
		a.logger.Info("任务历史已批量清理", "older_than_days", input.OlderThanDays, "jobs", result.Jobs, "artifacts", result.Artifacts, "input_files", result.InputFiles, "reclaimed_bytes", result.ReclaimedBytes)
	}
	writeJSON(writer, http.StatusOK, result)
}

func (a *API) handleJobCleanupError(writer http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrJobActive):
		writeError(writer, http.StatusConflict, "job_active", "排队或运行中的任务不能删除")
	case errors.Is(err, store.ErrJobSlotHeld):
		writeError(writer, http.StatusConflict, "job_slot_held", "任务仍保留恢复名额，确认远端状态并释放后才能删除")
	default:
		a.handleError(writer, err)
	}
}
