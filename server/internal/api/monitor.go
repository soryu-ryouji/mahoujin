package api

import (
	"crypto/subtle"
	"net/http"
	"strings"
	"sync"
	"time"

	"mahoujin/server/internal/model"
)

const monitorStaleAfter = 15 * time.Second

type clientMonitor struct {
	mu    sync.RWMutex
	hosts map[string]model.HostMonitor
}

func newClientMonitor() *clientMonitor {
	return &clientMonitor{hosts: make(map[string]model.HostMonitor)}
}

func (m *clientMonitor) record(heartbeat model.ClientHeartbeat, receivedAt time.Time) model.HostMonitor {
	monitor := model.HostMonitor{
		ClientID: heartbeat.ClientID, HostID: heartbeat.HostID, ReceivedAt: receivedAt.UTC(), GPUs: append([]model.GPUMetrics(nil), heartbeat.GPUs...),
	}
	m.mu.Lock()
	m.hosts[heartbeat.HostID] = monitor
	m.mu.Unlock()
	return monitor
}

func (m *clientMonitor) snapshot(hostID string, now time.Time) *model.HostMonitor {
	m.mu.RLock()
	monitor, ok := m.hosts[hostID]
	m.mu.RUnlock()
	if !ok {
		return nil
	}
	monitor.Stale = now.Sub(monitor.ReceivedAt) > monitorStaleAfter
	monitor.GPUs = append([]model.GPUMetrics(nil), monitor.GPUs...)
	return &monitor
}

func (a *API) SetClientToken(token string) {
	a.clientToken = token
}

func (a *API) handleClientHeartbeat(writer http.ResponseWriter, request *http.Request) {
	if a.clientToken == "" {
		writeError(writer, http.StatusServiceUnavailable, "client_disabled", "Server 未配置 MAHOUJIN_CLIENT_TOKEN 或 --client-token")
		return
	}
	token := ""
	if authorization := request.Header.Get("Authorization"); strings.HasPrefix(authorization, "Bearer ") {
		token = strings.TrimSpace(strings.TrimPrefix(authorization, "Bearer "))
	}
	if subtle.ConstantTimeCompare([]byte(token), []byte(a.clientToken)) != 1 {
		writeError(writer, http.StatusUnauthorized, "unauthorized", "无效或缺失的 client token")
		return
	}
	var heartbeat model.ClientHeartbeat
	if err := decodeJSON(writer, request, &heartbeat); err != nil {
		a.handleError(writer, err)
		return
	}
	heartbeat.ClientID = strings.TrimSpace(heartbeat.ClientID)
	heartbeat.HostID = strings.TrimSpace(heartbeat.HostID)
	if !namePattern.MatchString(heartbeat.ClientID) || !namePattern.MatchString(heartbeat.HostID) {
		writeError(writer, http.StatusBadRequest, "validation", "clientId 和 hostId 需为 1-64 位字母、数字、点、下划线或连字符")
		return
	}
	if len(heartbeat.GPUs) > 128 {
		writeError(writer, http.StatusBadRequest, "validation", "单个主机 GPU 数量不能超过 128")
		return
	}
	for _, gpu := range heartbeat.GPUs {
		if gpu.Index < 0 || gpu.MemoryTotal < 0 || gpu.MemoryUsed < 0 || gpu.MemoryFree < 0 || (gpu.Utilization != nil && (*gpu.Utilization < 0 || *gpu.Utilization > 100)) {
			writeError(writer, http.StatusBadRequest, "validation", "GPU 指标超出有效范围")
			return
		}
	}
	if heartbeat.GPUs == nil {
		heartbeat.GPUs = []model.GPUMetrics{}
	}
	monitor := a.monitor.record(heartbeat, time.Now())
	writeJSON(writer, http.StatusOK, monitor)
}

func (a *API) handleNodeMonitor(writer http.ResponseWriter, request *http.Request) {
	node, err := a.store.GetNode(request.Context(), request.PathValue("id"))
	if err != nil {
		a.handleError(writer, err)
		return
	}
	writeJSON(writer, http.StatusOK, map[string]any{"monitor": a.monitor.snapshot(node.HostID, time.Now())})
}
