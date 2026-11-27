package api

import (
	"bytes"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"mahoujin/server/internal/ids"
	"mahoujin/server/internal/model"
	"mahoujin/server/internal/scheduler"
	"mahoujin/server/internal/store"
)

type API struct {
	store          *store.Store
	scheduler      *scheduler.Scheduler
	token          string
	clientToken    string
	webDir         string
	logger         *slog.Logger
	handler        http.Handler
	discoveryMu    sync.Mutex
	discoveryLocks map[string]chan struct{}
	monitor        *clientMonitor
}

func New(store *store.Store, scheduler *scheduler.Scheduler, token, webDir string, logger *slog.Logger) *API {
	if logger == nil {
		logger = slog.Default()
	}
	a := &API{store: store, scheduler: scheduler, token: token, webDir: webDir, logger: logger, monitor: newClientMonitor()}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/health", a.handleHealth)
	mux.HandleFunc("GET /api/v1/summary", a.handleSummary)
	mux.HandleFunc("GET /api/v1/nodes", a.handleListNodes)
	mux.HandleFunc("POST /api/v1/nodes", a.handleCreateNode)
	mux.HandleFunc("PUT /api/v1/nodes/{id}", a.handleUpdateNode)
	mux.HandleFunc("DELETE /api/v1/nodes/{id}", a.handleDeleteNode)
	mux.HandleFunc("POST /api/v1/nodes/{id}/check", a.handleCheckNode)
	mux.HandleFunc("POST /api/v1/nodes/{id}/discover", a.handleDiscoverNode)
	mux.HandleFunc("GET /api/v1/nodes/{id}/monitor", a.handleNodeMonitor)
	mux.HandleFunc("POST /api/v1/client/heartbeat", a.handleClientHeartbeat)
	mux.HandleFunc("POST /api/v1/hosts/{hostId}/unblock", a.handleUnblockHost)
	mux.HandleFunc("GET /api/v1/pipelines", a.handleListPipelines)
	mux.HandleFunc("POST /api/v1/pipelines", a.handleCreatePipeline)
	mux.HandleFunc("PUT /api/v1/pipelines/{name}", a.handleUpdatePipeline)
	mux.HandleFunc("DELETE /api/v1/pipelines/{name}", a.handleDeletePipeline)
	mux.HandleFunc("POST /api/v1/jobs", a.handleCreateJob)
	mux.HandleFunc("GET /api/v1/jobs", a.handleListJobs)
	mux.HandleFunc("GET /api/v1/jobs/{id}", a.handleGetJob)
	mux.HandleFunc("POST /api/v1/jobs/{id}/cancel", a.handleCancelJob)
	mux.HandleFunc("GET /api/v1/artifacts/{id}/content", a.handleArtifact)
	if webDir != "" {
		mux.HandleFunc("/", a.handleWeb)
	}
	a.handler = a.recoverPanic(a.securityHeaders(a.authenticate(mux)))
	return a
}

func (a *API) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	a.handler.ServeHTTP(writer, request)
}

func (a *API) authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/api/v1/client/heartbeat" {
			next.ServeHTTP(writer, request)
			return
		}
		if a.token == "" || !strings.HasPrefix(request.URL.Path, "/api/v1/") || request.URL.Path == "/api/v1/health" {
			next.ServeHTTP(writer, request)
			return
		}
		token := ""
		if authorization := request.Header.Get("Authorization"); strings.HasPrefix(authorization, "Bearer ") {
			token = strings.TrimSpace(strings.TrimPrefix(authorization, "Bearer "))
		} else {
			token = request.Header.Get("X-API-Key")
		}
		if subtle.ConstantTimeCompare([]byte(token), []byte(a.token)) != 1 {
			writeError(writer, http.StatusUnauthorized, "unauthorized", "无效或缺失的 API token")
			return
		}
		next.ServeHTTP(writer, request)
	})
}

func (a *API) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("X-Content-Type-Options", "nosniff")
		writer.Header().Set("Referrer-Policy", "no-referrer")
		if strings.HasPrefix(request.URL.Path, "/api/") {
			writer.Header().Set("Cache-Control", "no-store")
		}
		next.ServeHTTP(writer, request)
	})
}

func (a *API) recoverPanic(next http.Handler) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		defer func() {
			if recovered := recover(); recovered != nil {
				a.logger.Error("HTTP panic", "path", request.URL.Path, "panic", recovered)
				writeError(writer, http.StatusInternalServerError, "internal", "服务器内部错误")
			}
		}()
		next.ServeHTTP(writer, request)
	})
}

func writeJSON(writer http.ResponseWriter, status int, value any) {
	writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	writer.WriteHeader(status)
	_ = json.NewEncoder(writer).Encode(value)
}

func writeError(writer http.ResponseWriter, status int, code, message string) {
	writeJSON(writer, status, map[string]any{"error": map[string]string{"code": code, "message": message}})
}

func decodeJSON(writer http.ResponseWriter, request *http.Request, destination any) error {
	request.Body = http.MaxBytesReader(writer, request.Body, 32<<20)
	decoder := json.NewDecoder(request.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(destination); err != nil {
		return invalid("请求 JSON 无效: %s", err.Error())
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return invalid("请求正文只能包含一个 JSON 值")
	}
	return nil
}

func (a *API) handleError(writer http.ResponseWriter, err error) {
	var validation *validationError
	switch {
	case errors.As(err, &validation):
		writeError(writer, http.StatusBadRequest, "validation", err.Error())
	case errors.Is(err, store.ErrNotFound):
		writeError(writer, http.StatusNotFound, "not_found", "资源不存在")
	case errors.Is(err, store.ErrNodeBusy):
		writeError(writer, http.StatusConflict, "node_busy", "节点有运行中的任务，不能修改或删除")
	case errors.Is(err, store.ErrHostBlocked):
		writeError(writer, http.StatusConflict, "host_blocked", "主机处于锁定状态，确认 GPU 空闲并解锁后才能修改或删除节点")
	case strings.Contains(err.Error(), "UNIQUE constraint failed"):
		writeError(writer, http.StatusConflict, "conflict", "名称或幂等键已存在")
	default:
		a.logger.Error("request failed", "error", err)
		writeError(writer, http.StatusInternalServerError, "internal", err.Error())
	}
}

func (a *API) handleHealth(writer http.ResponseWriter, _ *http.Request) {
	writeJSON(writer, http.StatusOK, map[string]string{"status": "ok"})
}

func (a *API) handleSummary(writer http.ResponseWriter, request *http.Request) {
	summary, err := a.store.Summary(request.Context())
	if err != nil {
		a.handleError(writer, err)
		return
	}
	writeJSON(writer, http.StatusOK, summary)
}

func (a *API) handleListNodes(writer http.ResponseWriter, request *http.Request) {
	nodes, err := a.store.ListNodes(request.Context())
	if err != nil {
		a.handleError(writer, err)
		return
	}
	writeJSON(writer, http.StatusOK, map[string]any{"items": nodes})
}

func (a *API) handleCreateNode(writer http.ResponseWriter, request *http.Request) {
	var input model.NodeInput
	if err := decodeJSON(writer, request, &input); err != nil {
		a.handleError(writer, err)
		return
	}
	input, err := a.validateNode(request.Context(), input)
	if err != nil {
		a.handleError(writer, err)
		return
	}
	now := time.Now()
	a.createNode(writer, request, input, now)
}

func (a *API) createNode(writer http.ResponseWriter, request *http.Request, input model.NodeInput, now time.Time) {
	blocked, err := a.store.HostBlocked(request.Context(), input.HostID)
	if err != nil {
		a.handleError(writer, err)
		return
	}
	node := model.Node{
		ID: ids.New("node"), Name: input.Name, Provider: input.Provider, BaseURL: input.BaseURL,
		HostID: input.HostID, Pipelines: input.Pipelines, Enabled: input.Enabled, Blocked: blocked, Health: model.HealthUnknown,
		CreatedAt: now, UpdatedAt: now,
	}
	if blocked {
		node.StatusMessage = "该主机处于锁定状态；确认 GPU 空闲后解锁"
	}
	if err := a.store.CreateNode(request.Context(), node); err != nil {
		a.handleError(writer, err)
		return
	}
	created, err := a.store.GetNode(request.Context(), node.ID)
	if err != nil {
		a.handleError(writer, err)
		return
	}
	writeJSON(writer, http.StatusCreated, created)
}

func (a *API) handleUpdateNode(writer http.ResponseWriter, request *http.Request) {
	id := request.PathValue("id")
	node, err := a.store.GetNode(request.Context(), id)
	if err != nil {
		a.handleError(writer, err)
		return
	}
	running, err := a.store.NodeHasRunningJob(request.Context(), id)
	if err != nil {
		a.handleError(writer, err)
		return
	}
	if running {
		writeError(writer, http.StatusConflict, "node_busy", "节点有运行中的任务，不能修改")
		return
	}
	var input model.NodeInput
	if err := decodeJSON(writer, request, &input); err != nil {
		a.handleError(writer, err)
		return
	}
	input, err = a.validateNode(request.Context(), input)
	if err != nil {
		a.handleError(writer, err)
		return
	}
	if input.HostID != node.HostID {
		blocked, blockErr := a.store.HostBlocked(request.Context(), input.HostID)
		if blockErr != nil {
			a.handleError(writer, blockErr)
			return
		}
		if blocked {
			writeError(writer, http.StatusConflict, "host_blocked", "目标主机处于锁定状态")
			return
		}
	}
	if node.BaseURL != input.BaseURL || node.Provider != input.Provider {
		node.Health = model.HealthUnknown
		node.StatusMessage = ""
		node.LastCheckedAt = nil
	}
	node.Name, node.Provider, node.BaseURL = input.Name, input.Provider, input.BaseURL
	node.HostID, node.Pipelines, node.Enabled = input.HostID, input.Pipelines, input.Enabled
	node.UpdatedAt = time.Now()
	if err := a.store.UpdateNode(request.Context(), node); err != nil {
		a.handleError(writer, err)
		return
	}
	writeJSON(writer, http.StatusOK, node)
}

func (a *API) handleDeleteNode(writer http.ResponseWriter, request *http.Request) {
	id := request.PathValue("id")
	running, err := a.store.NodeHasRunningJob(request.Context(), id)
	if err != nil {
		a.handleError(writer, err)
		return
	}
	if running {
		writeError(writer, http.StatusConflict, "node_busy", "节点有运行中的任务，不能删除")
		return
	}
	if err := a.store.DeleteNode(request.Context(), id); err != nil {
		a.handleError(writer, err)
		return
	}
	writer.WriteHeader(http.StatusNoContent)
}

func (a *API) handleCheckNode(writer http.ResponseWriter, request *http.Request) {
	id := request.PathValue("id")
	err := a.scheduler.CheckNode(request.Context(), id)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		a.logger.Info("manual node check", "node_id", id, "error", err)
	}
	node, getErr := a.store.GetNode(request.Context(), id)
	if getErr != nil {
		a.handleError(writer, getErr)
		return
	}
	writeJSON(writer, http.StatusOK, node)
}

func (a *API) handleUnblockHost(writer http.ResponseWriter, request *http.Request) {
	hostID := request.PathValue("hostId")
	if !namePattern.MatchString(hostID) {
		writeError(writer, http.StatusBadRequest, "validation", "无效的 hostId")
		return
	}
	running, err := a.store.HostHasRunningJob(request.Context(), hostID)
	if err != nil {
		a.handleError(writer, err)
		return
	}
	if running {
		writeError(writer, http.StatusConflict, "host_busy", "该主机仍有运行中的任务，不能解锁")
		return
	}
	if err := a.store.UnblockHost(request.Context(), hostID); err != nil {
		a.handleError(writer, err)
		return
	}
	nodes, err := a.store.ListNodes(request.Context())
	if err != nil {
		a.handleError(writer, err)
		return
	}
	writeJSON(writer, http.StatusOK, map[string]any{"items": nodes})
}

func (a *API) handleListPipelines(writer http.ResponseWriter, request *http.Request) {
	pipelines, err := a.store.ListPipelines(request.Context())
	if err != nil {
		a.handleError(writer, err)
		return
	}
	writeJSON(writer, http.StatusOK, map[string]any{"items": pipelines})
}

func (a *API) handleCreatePipeline(writer http.ResponseWriter, request *http.Request) {
	var input model.PipelineInput
	if err := decodeJSON(writer, request, &input); err != nil {
		a.handleError(writer, err)
		return
	}
	input, err := validatePipeline(input)
	if err != nil {
		a.handleError(writer, err)
		return
	}
	now := time.Now()
	pipeline := model.Pipeline{Name: input.Name, Kind: input.Kind, Provider: input.Provider,
		Description: input.Description, Config: input.Config, CreatedAt: now, UpdatedAt: now}
	if err := a.store.CreatePipeline(request.Context(), pipeline); err != nil {
		a.handleError(writer, err)
		return
	}
	writeJSON(writer, http.StatusCreated, pipeline)
}

func (a *API) handleUpdatePipeline(writer http.ResponseWriter, request *http.Request) {
	originalName := request.PathValue("name")
	var input model.PipelineInput
	if err := decodeJSON(writer, request, &input); err != nil {
		a.handleError(writer, err)
		return
	}
	if input.Name == "" {
		input.Name = originalName
	}
	input, err := validatePipeline(input)
	if err != nil {
		a.handleError(writer, err)
		return
	}
	if input.Name != originalName {
		writeError(writer, http.StatusBadRequest, "rename_unsupported", "首版不支持重命名管线，请新建管线")
		return
	}
	pipeline, err := a.store.GetPipeline(request.Context(), originalName)
	if err != nil {
		a.handleError(writer, err)
		return
	}
	if pipeline.Kind != input.Kind || pipeline.Provider != input.Provider {
		writeError(writer, http.StatusBadRequest, "immutable_pipeline_type", "管线的 kind 和 provider 不可修改，请新建管线")
		return
	}
	pipeline.Kind, pipeline.Provider, pipeline.Description = input.Kind, input.Provider, input.Description
	pipeline.Config, pipeline.UpdatedAt = input.Config, time.Now()
	if err := a.store.UpdatePipeline(request.Context(), originalName, pipeline); err != nil {
		a.handleError(writer, err)
		return
	}
	writeJSON(writer, http.StatusOK, pipeline)
}

func (a *API) handleDeletePipeline(writer http.ResponseWriter, request *http.Request) {
	name := request.PathValue("name")
	nodes, err := a.store.ListNodes(request.Context())
	if err != nil {
		a.handleError(writer, err)
		return
	}
	for _, node := range nodes {
		for _, pipeline := range node.Pipelines {
			if pipeline == name {
				writeError(writer, http.StatusConflict, "pipeline_in_use", "仍有节点关联该管线")
				return
			}
		}
	}
	hasJobs, err := a.store.PipelineHasJobs(request.Context(), name)
	if err != nil {
		a.handleError(writer, err)
		return
	}
	if hasJobs {
		writeError(writer, http.StatusConflict, "pipeline_in_use", "已有任务引用该管线，不能删除")
		return
	}
	if err := a.store.DeletePipeline(request.Context(), name); err != nil {
		a.handleError(writer, err)
		return
	}
	writer.WriteHeader(http.StatusNoContent)
}

func (a *API) handleCreateJob(writer http.ResponseWriter, request *http.Request) {
	key := strings.TrimSpace(request.Header.Get("Idempotency-Key"))
	if key == "" || len(key) > 128 {
		writeError(writer, http.StatusBadRequest, "idempotency_required", "Idempotency-Key 请求头必填，且不能超过 128 个字符")
		return
	}
	var input model.JobInput
	if err := decodeJSON(writer, request, &input); err != nil {
		a.handleError(writer, err)
		return
	}
	input.Pipeline = strings.TrimSpace(input.Pipeline)
	pipeline, err := a.store.GetPipeline(request.Context(), input.Pipeline)
	if err != nil {
		a.handleError(writer, err)
		return
	}
	if len(input.Input) == 0 || string(input.Input) == "null" {
		input.Input = json.RawMessage(`{}`)
	}
	if !json.Valid(input.Input) {
		writeError(writer, http.StatusBadRequest, "validation", "input 必须是有效 JSON")
		return
	}
	decoder := json.NewDecoder(bytes.NewReader(input.Input))
	decoder.UseNumber()
	var object map[string]any
	if err := decoder.Decode(&object); err != nil || object == nil {
		writeError(writer, http.StatusBadRequest, "validation", "input 必须是 JSON 对象")
		return
	}
	input.Input, _ = json.Marshal(object)
	if input.MaxAttempts == 0 {
		input.MaxAttempts = 1
	}
	if input.MaxAttempts < 1 || input.MaxAttempts > 5 {
		writeError(writer, http.StatusBadRequest, "validation", "maxAttempts 必须在 1-5 之间")
		return
	}
	now := time.Now()
	job := model.Job{ID: ids.New("job"), IdempotencyKey: key, Pipeline: pipeline.Name, Kind: pipeline.Kind,
		Provider: pipeline.Provider, Input: input.Input, Status: model.JobQueued, MaxAttempts: input.MaxAttempts,
		CreatedAt: now, UpdatedAt: now}
	createdJob, created, err := a.store.CreateJob(request.Context(), job)
	if err != nil {
		a.handleError(writer, err)
		return
	}
	if !created {
		if createdJob.Pipeline != job.Pipeline || createdJob.Provider != job.Provider || string(createdJob.Input) != string(job.Input) || createdJob.MaxAttempts != job.MaxAttempts {
			writeError(writer, http.StatusConflict, "idempotency_conflict", "该幂等键已用于不同的任务参数")
			return
		}
		writeJSON(writer, http.StatusOK, createdJob)
		return
	}
	writeJSON(writer, http.StatusAccepted, createdJob)
}

func (a *API) handleListJobs(writer http.ResponseWriter, request *http.Request) {
	status := model.JobStatus(request.URL.Query().Get("status"))
	switch status {
	case "", model.JobQueued, model.JobRunning, model.JobSucceeded, model.JobFailed, model.JobCancelled:
	default:
		writeError(writer, http.StatusBadRequest, "validation", "无效的任务状态")
		return
	}
	limit := 100
	if raw := request.URL.Query().Get("limit"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 || parsed > 500 {
			writeError(writer, http.StatusBadRequest, "validation", "limit 必须在 1-500 之间")
			return
		}
		limit = parsed
	}
	jobs, err := a.store.ListJobs(request.Context(), status, limit)
	if err != nil {
		a.handleError(writer, err)
		return
	}
	writeJSON(writer, http.StatusOK, map[string]any{"items": jobs})
}

func (a *API) handleGetJob(writer http.ResponseWriter, request *http.Request) {
	job, err := a.store.GetJob(request.Context(), request.PathValue("id"))
	if err != nil {
		a.handleError(writer, err)
		return
	}
	writeJSON(writer, http.StatusOK, job)
}

func (a *API) handleCancelJob(writer http.ResponseWriter, request *http.Request) {
	id := request.PathValue("id")
	cancelErr := a.scheduler.Cancel(request.Context(), id)
	if errors.Is(cancelErr, scheduler.ErrCancellationUnconfirmed) {
		writeError(writer, http.StatusConflict, "cancel_unconfirmed", "远端取消未确认；任务已取消本地等待，主机已锁定，确认 GPU 空闲后可解锁")
		return
	}
	if cancelErr != nil && !errors.Is(cancelErr, store.ErrNotFound) {
		a.handleError(writer, cancelErr)
		return
	}
	job, err := a.store.GetJob(request.Context(), id)
	if err != nil {
		a.handleError(writer, err)
		return
	}
	writeJSON(writer, http.StatusOK, job)
}

func (a *API) handleArtifact(writer http.ResponseWriter, request *http.Request) {
	stored, err := a.store.GetArtifact(request.Context(), request.PathValue("id"))
	if err != nil {
		a.handleError(writer, err)
		return
	}
	file, err := os.Open(stored.StoragePath)
	if err != nil {
		a.handleError(writer, err)
		return
	}
	defer file.Close()
	writer.Header().Set("Content-Type", stored.Artifact.MediaType)
	writer.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": stored.Artifact.Name}))
	http.ServeContent(writer, request, stored.Artifact.Name, stored.Artifact.CreatedAt, file)
}

func (a *API) handleWeb(writer http.ResponseWriter, request *http.Request) {
	if strings.HasPrefix(request.URL.Path, "/api/") {
		writeError(writer, http.StatusNotFound, "not_found", "API 路径不存在")
		return
	}
	if request.Method != http.MethodGet && request.Method != http.MethodHead {
		writeError(writer, http.StatusMethodNotAllowed, "method_not_allowed", "不支持的请求方法")
		return
	}
	root, err := os.OpenRoot(a.webDir)
	if err != nil {
		a.handleError(writer, err)
		return
	}
	defer root.Close()
	cleanPath := strings.TrimPrefix(path.Clean("/"+request.URL.Path), "/")
	file, err := root.Open(cleanPath)
	if err == nil {
		info, statErr := file.Stat()
		if statErr == nil && !info.IsDir() {
			defer file.Close()
			http.ServeContent(writer, request, cleanPath, info.ModTime(), file)
			return
		}
		file.Close()
	}
	file, err = root.Open("index.html")
	if err != nil {
		a.handleError(writer, err)
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		a.handleError(writer, err)
		return
	}
	http.ServeContent(writer, request, "index.html", info.ModTime(), file)
}
