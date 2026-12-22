package api

import (
	"crypto/subtle"
	"errors"
	"net"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"mahoujin/contracts/bundle"
	"mahoujin/contracts/release"
	"mahoujin/server/internal/model"
	"mahoujin/server/internal/store"
)

const (
	monitorStaleAfter = model.HeartbeatTimeout
	// monitorRetention keeps a disconnected client visible as offline for a
	// while instead of making it vanish as soon as its heartbeat expires.
	monitorRetention        = 5 * time.Minute
	maxPipelinesPerResource = 64
)

type clientMonitor struct {
	mu      sync.RWMutex
	clients map[string]model.ClientMonitor
}

func newClientMonitor() *clientMonitor {
	return &clientMonitor{clients: make(map[string]model.ClientMonitor)}
}

func cloneResources(resources []model.ClientResource) []model.ClientResource {
	copied := make([]model.ClientResource, len(resources))
	for index, resource := range resources {
		copied[index] = resource
		copied[index].Conflicts = slices.Clone(resource.Conflicts)
		copied[index].Pipelines = append([]string{}, resource.Pipelines...)
		copied[index].Capability.Kinds = slices.Clone(resource.Capability.Kinds)
		copied[index].Capability.Example = slices.Clone(resource.Capability.Example)
	}
	return copied
}

func cloneGPUs(gpus []model.GPUMetrics) []model.GPUMetrics {
	copied := make([]model.GPUMetrics, len(gpus))
	copy(copied, gpus)
	return copied
}

func cloneSystem(system *model.SystemMetrics) *model.SystemMetrics {
	if system == nil {
		return nil
	}
	copied := *system
	if system.CPUUtilization != nil {
		utilization := *system.CPUUtilization
		copied.CPUUtilization = &utilization
	}
	return &copied
}

func (m *clientMonitor) record(heartbeat model.ClientHeartbeat, receivedAt time.Time, peerIP string) (model.ClientMonitor, string) {
	monitor := model.ClientMonitor{
		Software: heartbeat.Software, Sync: heartbeat.Sync,
		ClientID: heartbeat.ClientID, HostID: heartbeat.HostID, WorkerURL: heartbeat.WorkerURL, PeerIP: peerIP,
		ReceivedAt: receivedAt.UTC(), System: cloneSystem(heartbeat.System), GPUs: cloneGPUs(heartbeat.GPUs),
		Resources: cloneResources(heartbeat.Resources),
	}
	m.mu.Lock()
	previous, exists := m.clients[heartbeat.ClientID]
	m.clients[heartbeat.ClientID] = monitor
	m.mu.Unlock()
	switch {
	case !exists:
		return monitor, "Client 已连接"
	case receivedAt.Sub(previous.ReceivedAt) > monitorStaleAfter:
		return monitor, "Client 已恢复连接"
	case previous.HostID != monitor.HostID || previous.WorkerURL != monitor.WorkerURL || !reflect.DeepEqual(previous.Resources, monitor.Resources):
		return monitor, "Client 资源已更新"
	default:
		return monitor, ""
	}
}

// peerAddress 是 TCP 对端的 IP。Server 直接监听时它就是 client 的真实来源地址；
// 放在 Server 前面的反向代理会改变这个值，此时应看 client 上报的 worker 地址。
func peerAddress(request *http.Request) string {
	host, _, err := net.SplitHostPort(request.RemoteAddr)
	if err != nil {
		return request.RemoteAddr
	}
	return host
}

func snapshotMonitor(monitor model.ClientMonitor, now time.Time) model.ClientMonitor {
	monitor.Stale = now.Sub(monitor.ReceivedAt) > monitorStaleAfter
	monitor.System = cloneSystem(monitor.System)
	monitor.GPUs = cloneGPUs(monitor.GPUs)
	monitor.Resources = cloneResources(monitor.Resources)
	return monitor
}

func (m *clientMonitor) snapshot(clientID string, now time.Time) *model.ClientMonitor {
	m.mu.RLock()
	monitor, ok := m.clients[clientID]
	m.mu.RUnlock()
	if !ok {
		return nil
	}
	snapshot := snapshotMonitor(monitor, now)
	return &snapshot
}

func (m *clientMonitor) remove(clientID string) {
	m.mu.Lock()
	delete(m.clients, clientID)
	m.mu.Unlock()
}

// snapshotAll returns every client seen within the retention window and drops
// older entries so stale clients do not accumulate in memory.
func (m *clientMonitor) snapshotAll(now time.Time) []model.ClientMonitor {
	m.mu.Lock()
	defer m.mu.Unlock()
	monitors := make([]model.ClientMonitor, 0, len(m.clients))
	for clientID, monitor := range m.clients {
		if now.Sub(monitor.ReceivedAt) > monitorRetention {
			delete(m.clients, clientID)
			continue
		}
		monitors = append(monitors, snapshotMonitor(monitor, now))
	}
	sort.Slice(monitors, func(i, j int) bool { return monitors[i].ClientID < monitors[j].ClientID })
	return monitors
}

func (a *API) SetClientToken(token string) {
	a.clientToken = token
}

func (a *API) authorizeClient(writer http.ResponseWriter, request *http.Request) bool {
	if a.clientToken == "" {
		writeError(writer, http.StatusServiceUnavailable, "client_disabled", "Server 未配置 MAHOUJIN_CLIENT_TOKEN 或 --client-token")
		return false
	}
	token := ""
	if authorization := request.Header.Get("Authorization"); strings.HasPrefix(authorization, "Bearer ") {
		token = strings.TrimSpace(strings.TrimPrefix(authorization, "Bearer "))
	}
	if subtle.ConstantTimeCompare([]byte(token), []byte(a.clientToken)) != 1 {
		writeError(writer, http.StatusUnauthorized, "unauthorized", "无效或缺失的 client token")
		return false
	}
	return true
}

func (a *API) applyHeartbeat(writer http.ResponseWriter, request *http.Request, heartbeat model.ClientHeartbeat, bootstrap *bundle.Bootstrap, reconfigure bool) {
	heartbeat.ClientID = strings.TrimSpace(heartbeat.ClientID)
	heartbeat.HostID = strings.TrimSpace(heartbeat.HostID)
	if !namePattern.MatchString(heartbeat.ClientID) || !namePattern.MatchString(heartbeat.HostID) {
		writeError(writer, http.StatusBadRequest, "validation", "clientId 和 hostId 需为 1-64 位字母、数字、点、下划线或连字符")
		return
	}
	if system := heartbeat.System; system != nil {
		if system.MemoryTotal < 0 || system.MemoryUsed < 0 || system.MemoryUsed > system.MemoryTotal ||
			(system.CPUUtilization != nil && (*system.CPUUtilization < 0 || *system.CPUUtilization > 100)) {
			writeError(writer, http.StatusBadRequest, "validation", "system 指标超出有效范围")
			return
		}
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
	resources := heartbeat.Resources
	inv := heartbeat.Sync
	draining := inv != nil && inv.Status != nil && inv.Status.State == "draining"
	var update *release.Manifest
	paused := false
	if software := heartbeat.Software; software != nil {
		if !software.Valid() {
			a.handleError(writer, invalid("无效的 Client 版本或更新状态"))
			return
		}
		if latest := a.latest(software.Platform); latest != nil && release.Newer(latest.Version, software.Version) {
			update = latest
		}
		paused = software.Paused()
	}
	// Keep bindings and publications intact so running jobs can finish,
	// but disable new claims before checking capacity.
	if paused || draining {
		for i := range resources {
			resources[i].Enabled = false
		}
	}
	heartbeat.Resources = resources
	if len(resources) > 0 {
		workerURL, err := normalizeWorkerURL(heartbeat.WorkerURL)
		if err != nil {
			a.handleError(writer, err)
			return
		}
		heartbeat.WorkerURL = workerURL
	} else {
		heartbeat.WorkerURL = ""
	}
	receivedAt := time.Now()
	nodes, warnings, err := a.store.ApplyHeartbeat(request.Context(), &heartbeat, receivedAt)
	if errors.Is(err, store.ErrDefinitionRequired) {
		writeError(writer, http.StatusConflict, "definition_required", err.Error())
		return
	}
	if err != nil {
		a.handleError(writer, err)
		return
	}
	ready := false
	if paused || draining || reconfigure {
		ready, err = a.store.CanRestartClient(request.Context(), heartbeat.ClientID, heartbeat.HostID)
		if err != nil {
			a.handleError(writer, err)
			return
		}
	}
	monitor, event := a.monitor.record(heartbeat, receivedAt, peerAddress(request))
	if event != "" {
		a.logger.Info(event, "client_id", monitor.ClientID, "host_id", monitor.HostID, "resources", len(monitor.Resources))
	}
	control, err := a.deploymentControl(request.Context(), monitor, ready && draining && !paused, paused)
	if err != nil {
		a.handleError(writer, err)
		return
	}
	if reconfigure && a.catalog != nil {
		control = &bundle.Control{Reconfigure: ready && !paused}
	}
	if control != nil && a.catalog != nil && heartbeat.Hello != "" {
		a.catalog.SignControl(control, heartbeat.ClientID, heartbeat.Hello)
	}
	writeJSON(writer, http.StatusOK, map[string]any{
		"bootstrap": bootstrap,
		"sync":      control,
		"monitor":   monitor, "resources": nodes, "warnings": warnings, "update": update, "restartReady": paused && ready,
	})
}

func normalizeWorkerURL(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", invalid("上报资源时必须提供可访问的 workerUrl")
	}
	parsed, err := url.Parse(value)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.User != nil {
		return "", invalid("workerUrl 必须是有效的 HTTP(S) 地址，且不能包含用户信息")
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" || (parsed.Path != "" && parsed.Path != "/") {
		return "", invalid("workerUrl 必须是 Client 执行服务的根地址，不能包含路径、查询参数或片段")
	}
	return strings.TrimRight(parsed.String(), "/"), nil
}

func (a *API) handleNodeMonitor(writer http.ResponseWriter, request *http.Request) {
	node, err := a.store.GetNode(request.Context(), request.PathValue("id"))
	if err != nil {
		a.handleError(writer, err)
		return
	}
	writeJSON(writer, http.StatusOK, map[string]any{"monitor": a.monitor.snapshot(node.ClientID, time.Now())})
}
