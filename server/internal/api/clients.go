package api

import (
	"context"
	"net/http"
	"sort"
	"time"

	"mahoujin/server/internal/model"
)

// clientAggregate joins the in-memory heartbeat snapshot with the resource
// nodes that heartbeat produced.
type clientAggregate struct {
	monitor       *model.ClientMonitor
	nodes         []model.Node
	lastHeartbeat *time.Time
}

// listClientViews builds the per-client view used by the console. Online
// clients come from the heartbeat monitor, so a client that declares no
// resources is still visible instead of disappearing from the resource list.
func (a *API) listClientViews(ctx context.Context, now time.Time) ([]model.ClientView, error) {
	nodes, err := a.store.ListNodes(ctx)
	if err != nil {
		return nil, err
	}
	counts := map[string]int{}
	runningByNode := make(map[string]model.Job)
	if runningJobs, jobsErr := a.store.ListRunningJobs(ctx); jobsErr == nil {
		for _, job := range runningJobs {
			if job.NodeID != "" {
				counts[job.NodeID]++
				runningByNode[job.NodeID] = job
			}
		}
	} else {
		a.logger.Warn("读取运行中任务失败，客户端忙碌状态可能不准确", "error", jobsErr)
	}

	groups := make(map[string]*clientAggregate)
	for _, monitor := range a.monitor.snapshotAll(now) {
		monitor := monitor
		receivedAt := monitor.ReceivedAt
		groups[monitor.ClientID] = &clientAggregate{monitor: &monitor, lastHeartbeat: &receivedAt}
	}
	for _, node := range nodes {
		if node.ClientID == "" {
			continue
		}
		group := groups[node.ClientID]
		if group == nil {
			group = &clientAggregate{}
			groups[node.ClientID] = group
		}
		group.nodes = append(group.nodes, node)
		if node.LastHeartbeatAt != nil && (group.lastHeartbeat == nil || node.LastHeartbeatAt.After(*group.lastHeartbeat)) {
			heartbeat := *node.LastHeartbeatAt
			group.lastHeartbeat = &heartbeat
		}
	}

	plans, err := a.store.Deployments(ctx)
	if err != nil {
		return nil, err
	}
	views := make([]model.ClientView, 0, len(groups))
	for clientID, group := range groups {
		view := model.ClientView{ClientID: clientID, GPUs: []model.GPUMetrics{}}
		if group.monitor != nil {
			view.Sync = group.monitor.Sync
			view.Software = group.monitor.Software
			if view.Software != nil {
				if latest := a.latest(view.Software.Platform); latest != nil {
					view.LatestVersion = latest.Version
				}
			}
			view.HostID = group.monitor.HostID
			view.WorkerURL = group.monitor.WorkerURL
			view.PeerIP = group.monitor.PeerIP
			view.System = cloneSystem(group.monitor.System)
			view.GPUs = append(view.GPUs, group.monitor.GPUs...)
		}
		if view.HostID == "" || view.WorkerURL == "" {
			for _, node := range group.nodes {
				if view.HostID == "" {
					view.HostID = node.HostID
				}
				if view.WorkerURL == "" {
					view.WorkerURL = node.WorkerURL
				}
			}
		}
		if group.lastHeartbeat != nil {
			heartbeat := *group.lastHeartbeat
			view.LastHeartbeat = &heartbeat
		}

		online := group.monitor != nil && !group.monitor.Stale
		// After a server restart the monitor is empty while node heartbeats
		// survive in SQLite for up to 30 seconds. Treat that window as online.
		if group.monitor == nil && view.LastHeartbeat != nil && now.Sub(*view.LastHeartbeat) <= monitorStaleAfter {
			online = true
		}
		view.Online = online
		view.Stale = !online

		view.Resources, view.PipelineCount = clientResourceStatuses(group, runningByNode)
		view.ResourceCount = len(view.Resources)
		for _, n := range group.nodes {
			view.RunningJobs += counts[n.ID]
		}
		if d, ok := plans[clientID]; ok {
			view.Deployment = &d
		}
		views = append(views, view)
	}
	sort.Slice(views, func(i, j int) bool {
		if views[i].Online != views[j].Online {
			return views[i].Online
		}
		return views[i].ClientID < views[j].ClientID
	})
	return views, nil
}

func clientResourceStatuses(group *clientAggregate, runningByNode map[string]model.Job) ([]model.ClientResourceStatus, int) {
	pipelines := make(map[string]struct{})
	addPipelines := func(names []string) {
		for _, name := range names {
			pipelines[name] = struct{}{}
		}
	}
	resources := make([]model.ClientResourceStatus, 0, len(group.nodes))
	if len(group.nodes) > 0 {
		for _, node := range group.nodes {
			status := model.ClientResourceStatus{
				Capability: node.Capability, Capacity: node.Capacity, InUse: node.InUse, ID: node.ResourceID, Name: node.Name, Provider: node.Provider,
				Pipelines: append([]string{}, node.Pipelines...), AutoPipelines: node.AutoPipelines,
				Enabled: node.Enabled, Health: node.Health, Blocked: node.Blocked, StatusMessage: node.StatusMessage,
			}
			if job, ok := runningByNode[node.ID]; ok {
				status.Busy = true
				status.RunningPipeline = job.Pipeline
			}
			resources = append(resources, status)
			addPipelines(node.Pipelines)
		}
	} else if group.monitor != nil {
		health := model.HealthUnknown
		if group.monitor.Stale {
			health = model.HealthOffline
		}
		for _, resource := range group.monitor.Resources {
			resources = append(resources, model.ClientResourceStatus{
				Capability: resource.Capability, Capacity: resource.Capacity, ID: resource.ID, Name: resource.Name, Provider: resource.Provider,
				Pipelines: append([]string{}, resource.Pipelines...), AutoPipelines: resource.AutoPipelines,
				Enabled: resource.Enabled, Health: health,
			})
			addPipelines(resource.Pipelines)
		}
	}
	sort.Slice(resources, func(i, j int) bool {
		if resources[i].Name != resources[j].Name {
			return resources[i].Name < resources[j].Name
		}
		return resources[i].ID < resources[j].ID
	})
	return resources, len(pipelines)
}

func (a *API) handleListClients(writer http.ResponseWriter, request *http.Request) {
	clients, err := a.listClientViews(request.Context(), time.Now())
	if err != nil {
		a.handleError(writer, err)
		return
	}
	writeJSON(writer, http.StatusOK, map[string]any{"items": clients, "catalog": a.catalog.Snapshot()})
}
