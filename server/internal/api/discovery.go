package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	"mahoujin/server/internal/model"
	"mahoujin/server/internal/store"
)

const (
	autoDiscoveryInterval = 5 * time.Minute
	autoDiscoveryTimeout  = 90 * time.Second
)

func (a *API) handleDiscoverNode(writer http.ResponseWriter, request *http.Request) {
	nodeID := request.PathValue("id")
	release, err := a.lockDiscovery(request.Context(), nodeID)
	if err != nil {
		a.handleError(writer, err)
		return
	}
	defer release()

	node, err := a.store.GetNode(request.Context(), nodeID)
	if err != nil {
		a.handleError(writer, err)
		return
	}
	if !a.scheduler.Providers().Capability(node).Discovery {
		writeError(writer, http.StatusBadRequest, "discovery_unsupported", "当前后端不支持资源发现")
		return
	}
	discovery, counts, warnings, err := a.discoverNode(request.Context(), node)
	if err != nil {
		if errors.Is(err, store.ErrNodeChanged) {
			writeError(writer, http.StatusConflict, "node_changed", "发现期间节点配置已变化，请重试")
			return
		}
		a.logger.Error("发现工作流失败", "node_id", node.ID, "error", err)
		writeError(writer, http.StatusBadGateway, "discovery_failed", err.Error())
		return
	}
	node, err = a.store.GetNode(request.Context(), node.ID)
	if err != nil {
		a.handleError(writer, err)
		return
	}
	for i := range discovery.Workflows {
		discovery.Workflows[i].Config = nil
	}
	writeJSON(writer, http.StatusOK, map[string]any{
		"node": node, "system": discovery.System, "models": discovery.Models, "workflows": discovery.Workflows,
		"warnings": warnings, "monitor": a.monitor.snapshot(node.ClientID, time.Now()),
		"imported": counts["imported"], "updated": counts["updated"], "existing": counts["existing"],
	})
}

// discoverNode synchronizes the executable ComfyUI workflows of one resource.
// It is shared by the manual API and the automatic heartbeat trigger.
func (a *API) discoverNode(ctx context.Context, node model.Node) (model.NodeDiscovery, map[string]int, []string, error) {
	discovery, err := a.scheduler.DiscoverNode(ctx, node.ID)
	if err != nil {
		a.recordDiscoveryFailure(node, err)
		return discovery, nil, nil, err
	}

	for _, w := range discovery.Workflows {
		if w.Executable && (!namePattern.MatchString(w.Pipeline) || !slices.Contains(a.scheduler.Providers().Capability(node).Kinds, w.Kind)) {
			err := fmt.Errorf("Client 发布的管线名称或类型无效 %q", w.Pipeline)
			a.recordDiscoveryFailure(node, err)
			return discovery, nil, nil, err
		}
	}
	counts, err := a.store.SyncDiscoveredPipelines(ctx, node, &discovery)
	if err != nil {
		if !errors.Is(err, store.ErrNodeChanged) {
			a.recordDiscoveryFailure(node, err)
		}
		return discovery, nil, nil, err
	}
	return discovery, counts, discovery.Warnings, nil
}

// maybeAutoDiscover starts discovery for resources that opted in and whose
// last attempt is older than the interval. The per-node lock and the global
// semaphore keep heartbeat traffic from piling up discovery work.
func (a *API) maybeAutoDiscover(nodes []model.Node) {
	now := time.Now()
	for _, node := range nodes {
		d := a.scheduler.Providers().Capability(node)
		if !node.AutoPipelines || !d.Discovery || !node.Enabled || node.Blocked ||
			node.Health == model.HealthOffline {
			continue
		}
		if node.LastDiscoveryAttemptAt != nil && now.Sub(*node.LastDiscoveryAttemptAt) < autoDiscoveryInterval {
			continue
		}
		go a.autoDiscoverNode(node)
	}
}

func (a *API) autoDiscoverNode(node model.Node) {
	release, ok := a.tryLockDiscovery(node.ID)
	if !ok {
		return
	}
	defer release()
	select {
	case a.discoverySem <- struct{}{}:
	default:
		return
	}
	defer func() { <-a.discoverySem }()

	ctx, cancel := context.WithTimeout(context.Background(), autoDiscoveryTimeout)
	defer cancel()
	discovery, counts, warnings, err := a.discoverNode(ctx, node)
	log := a.logger.With("client_id", node.ClientID, "resource_id", node.ResourceID)
	if err != nil {
		if node.DiscoveryError != err.Error() {
			log.Warn("自动发现失败", "error", err)
		} else {
			log.Debug("自动发现仍不可用", "error", err)
		}
		return
	}
	if node.DiscoveryError != "" {
		log.Info("自动发现已恢复")
	}
	if counts["imported"]+counts["updated"] > 0 || node.LastDiscoveredAt == nil {
		log.Info("工作流已同步", "workflows", len(discovery.Workflows), "imported", counts["imported"], "updated", counts["updated"])
	} else {
		log.Debug("工作流无变化", "existing", counts["existing"])
	}
	for _, warning := range warnings {
		log.Warn("自动发现提示", "warning", warning)
	}
}

func (a *API) recordDiscoveryFailure(node model.Node, cause error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := a.store.SetNodeDiscoveryFailure(ctx, node, cause.Error(), time.Now()); err != nil &&
		!errors.Is(err, store.ErrNodeChanged) {
		a.logger.Warn("记录资源发现失败状态失败", "node_id", node.ID, "error", err)
	}
}

func (a *API) lockDiscovery(ctx context.Context, nodeID string) (func(), error) {
	a.discoveryMu.Lock()
	if a.discoveryLocks == nil {
		a.discoveryLocks = make(map[string]chan struct{})
	}
	lock := a.discoveryLocks[nodeID]
	if lock == nil {
		lock = make(chan struct{}, 1)
		a.discoveryLocks[nodeID] = lock
	}
	a.discoveryMu.Unlock()
	select {
	case lock <- struct{}{}:
		return func() { <-lock }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (a *API) tryLockDiscovery(nodeID string) (func(), bool) {
	a.discoveryMu.Lock()
	if a.discoveryLocks == nil {
		a.discoveryLocks = make(map[string]chan struct{})
	}
	lock := a.discoveryLocks[nodeID]
	if lock == nil {
		lock = make(chan struct{}, 1)
		a.discoveryLocks[nodeID] = lock
	}
	a.discoveryMu.Unlock()
	select {
	case lock <- struct{}{}:
		return func() { <-lock }, true
	default:
		return nil, false
	}
}
