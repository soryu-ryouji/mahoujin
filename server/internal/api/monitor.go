package api

import (
	"crypto/subtle"
	"errors"
	"net"
	"net/http"
	"net/url"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"mahoujin/contracts/release"
	"mahoujin/server/internal/model"
	"mahoujin/server/internal/provider"
	"mahoujin/server/internal/store"
)

const (
	monitorStaleAfter = model.HeartbeatTimeout
	// monitorRetention keeps a disconnected client visible as offline for a
	// while instead of making it vanish as soon as its heartbeat expires.
	monitorRetention        = 5 * time.Minute
	maxClientResources      = 32
	maxPipelinesPerResource = 64
)

var providerPattern = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)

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

func (a *API) handleClientHeartbeat(writer http.ResponseWriter, request *http.Request) {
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
	if len(heartbeat.Resources) > maxClientResources {
		a.handleError(writer, invalid("单个 client 上报的资源不能超过 %d 个", maxClientResources))
		return
	}
	resources, err := normalizeClientResources(heartbeat.Resources)
	if err != nil {
		a.handleError(writer, err)
		return
	}
	draining := false
	if inv := heartbeat.Sync; inv != nil {
		if !inv.Valid() || !slices.ContainsFunc(resources, func(r model.ClientResource) bool {
			return r.ID == inv.Resource && r.Provider == "comfyui" && !r.AutoPipelines
		}) {
			a.handleError(writer, invalid("无效的同步资源或清单"))
			return
		}
		// Check digests before ApplyHeartbeat strips the publications. A
		// manifest must describe the exact local pipeline being published.
		for _, r := range resources {
			if r.ID != inv.Resource {
				continue
			}
			published := make(map[string]string, len(r.Publications))
			for _, p := range r.Publications {
				published[p.Name] = p.Digest
			}
			for _, offer := range inv.Offers {
				for _, p := range offer.Pipelines {
					if published[p.Path] != p.SHA256 {
						a.handleError(writer, invalid("资源包与已发布管线不匹配"))
						return
					}
				}
			}
		}
		draining = inv.Status != nil && inv.Status.State == "draining"
	}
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
	if paused || draining {
		ready, err = a.store.CanRestartClient(request.Context(), heartbeat.ClientID)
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
	a.maybeAutoDiscover(nodes)
	writeJSON(writer, http.StatusOK, map[string]any{
		"sync":    control,
		"monitor": monitor, "resources": nodes, "warnings": warnings, "update": update, "restartReady": paused && ready,
	})
}

var bindingPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)

func normalizeClientResources(input []model.ClientResource) ([]model.ClientResource, error) {
	resources := make([]model.ClientResource, 0, len(input))
	seen := make(map[string]bool, len(input))
	for _, resource := range input {
		resource.ID = strings.TrimSpace(resource.ID)
		resource.Name = strings.TrimSpace(resource.Name)
		resource.Provider = model.Provider(strings.ToLower(strings.TrimSpace(string(resource.Provider))))
		if !namePattern.MatchString(resource.ID) {
			return nil, invalid("资源 id %q 需为 1-64 位字母、数字、点、下划线或连字符", resource.ID)
		}
		if seen[resource.ID] {
			return nil, invalid("资源 id %s 重复", resource.ID)
		}
		seen[resource.ID] = true
		if resource.Name == "" {
			resource.Name = resource.ID
		}
		if len([]rune(resource.Name)) > 100 {
			return nil, invalid("资源名称不能超过 100 个字符")
		}
		if !providerPattern.MatchString(string(resource.Provider)) {
			return nil, invalid("资源 %s 的 provider 无效：%s", resource.ID, resource.Provider)
		}
		cap := resource.Capability
		if !bindingPattern.MatchString(resource.Binding) || cap.ID != resource.Provider || strings.TrimSpace(cap.Label) == "" || len(cap.Label) > 100 ||
			len(cap.Kinds) == 0 || len(cap.Kinds) > 32 || cap.Discovery != resource.AutoPipelines ||
			(cap.Target != provider.Host && cap.Target != provider.Slots) || resource.Capacity < 1 || resource.Capacity > 128 || (cap.Target == provider.Host && resource.Capacity != 1) {
			return nil, invalid("资源 %s 的能力声明、绑定或并发数无效", resource.ID)
		}
		for i, k := range cap.Kinds {
			if !namePattern.MatchString(string(k)) || slices.Contains(cap.Kinds[:i], k) {
				return nil, invalid("资源 %s 的类型声明无效", resource.ID)
			}
		}
		if len(resource.Publications) > maxPipelinesPerResource {
			return nil, invalid("资源 %s 关联的管线不能超过 %d 个", resource.ID, maxPipelinesPerResource)
		}
		seenPipelines := map[string]bool{}
		for _, pub := range resource.Publications {
			if !namePattern.MatchString(pub.Name) || seenPipelines[pub.Name] || !bindingPattern.MatchString(pub.Digest) {
				return nil, invalid("资源 %s 发布的管线 %s 名称重复、无效或摘要无效", resource.ID, pub.Name)
			}
			seenPipelines[pub.Name] = true
			if p := pub.Definition; p != nil {
				if p.Name != pub.Name || p.Provider != resource.Provider || !slices.Contains(cap.Kinds, p.Kind) {
					return nil, invalid("管线 %s 与资源 %s 的名称、后端或类型不匹配", pub.Name, resource.ID)
				}
				expected, err := p.Publication()
				if err != nil {
					return nil, invalid("管线 %s: %v", pub.Name, err)
				}
				if expected.Digest != pub.Digest {
					return nil, invalid("管线 %s 的发布摘要不匹配", pub.Name)
				}
			}
		}
		resources = append(resources, resource)
	}
	return resources, nil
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
