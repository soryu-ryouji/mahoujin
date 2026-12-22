package api

import (
	"context"
	"crypto/sha256"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"mahoujin/contracts/bundle"
	"mahoujin/server/internal/catalog"
	"mahoujin/server/internal/ids"
	"mahoujin/server/internal/model"
)

// Serialize admission, cancellation and the transition to non-cancellable
// activation. Never store a download ticket in SQLite or a monitoring DTO.
type deploymentQueue struct {
	sync.Mutex
	tickets map[string]string
}

func (a *API) handleCache(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Bundles []string `json:"bundles"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		a.handleError(w, err)
		return
	}
	if a.catalog == nil || len(req.Bundles) == 0 || len(req.Bundles) > 32 {
		a.handleError(w, invalid("请选择 1–32 个目录资源包"))
		return
	}
	packs, err := a.catalog.Plan(req.Bundles)
	if err != nil {
		a.handleError(w, invalid("%s", err))
		return
	}
	a.catalog.Request("", packs)
	writeJSON(w, http.StatusAccepted, a.catalog.Snapshot())
}

func (a *API) handleDeploy(w http.ResponseWriter, r *http.Request) {
	var req bundle.Request
	if err := decodeJSON(w, r, &req); err != nil {
		a.handleError(w, err)
		return
	}
	clear := req.Replace && req.Bundles != nil && len(req.Bundles) == 0
	if (!clear && len(req.Bundles) == 0) || len(req.Bundles) > 32 {
		a.handleError(w, invalid("请选择 1–32 个资源包，清空分配须明确设置 replace 并传入空数组"))
		return
	}
	stripe := sha256.Sum256([]byte(req.Target))
	lock := &a.clientLocks[int(stripe[0])%len(a.clientLocks)]
	lock.Lock()
	defer lock.Unlock()
	t := a.monitor.snapshot(req.Target, time.Now())
	if a.catalog == nil || t == nil || t.Stale || t.Sync == nil || t.Sync.ProfileID != a.catalog.Profile().Digest() {
		a.handleError(w, invalid("目标未上线或尚未完成 Server 配置同步"))
		return
	}
	selected, err := a.catalog.Plan(req.Bundles)
	if err != nil {
		a.handleError(w, invalid("%s", err))
		return
	}
	a.deployments.Lock()
	defer a.deployments.Unlock()
	old, err := a.store.Deployment(r.Context(), req.Target)
	if err != nil {
		a.handleError(w, err)
		return
	}
	if old.Active() && old.ProfileID == t.Sync.ProfileID {
		writeError(w, 409, "deploying", "目标已有部署任务")
		return
	}
	if old.ProfileID == "" || old.Resource != t.Sync.Resource {
		old.Assigned, old.AssignedRefs = nil, nil
	}
	if !req.Replace && len(old.Assigned) > 0 {
		selected, err = a.catalog.Merge(old.Assigned, selected)
		if err != nil {
			a.handleError(w, invalid("%s", err))
			return
		}
	}
	d, err := newDeployment(req, t.Sync, selected)
	if err != nil {
		a.handleError(w, err)
		return
	}
	d.Assigned, d.AssignedRefs = old.Assigned, old.AssignedRefs
	d.CacheRefs = a.catalog.CacheRefs(selected)
	if catalog.NeedsCache(selected) {
		d.Bundles, d.Total = nil, 0
		d.Message = "等待 Server 缓存所选资源和依赖"
	}
	if err := a.store.SaveDeployment(r.Context(), d); err != nil {
		a.handleError(w, err)
		return
	}
	delete(a.deployments.tickets, old.ID)
	a.catalog.Request(d.ID, selected)
	a.catalog.Release(old.ID)
	writeJSON(w, http.StatusAccepted, d)
}

func newDeployment(req bundle.Request, inv *bundle.Inventory, selected []bundle.Manifest) (bundle.Deployment, error) {
	// Persist the full immutable selection, not just the roots chosen in
	// the UI. Grants, progress, restarts and completion use these same IDs.
	req.Bundles = make([]string, len(selected))
	for i, m := range selected {
		req.Bundles[i] = m.Revision
	}
	d := bundle.Deployment{Request: req, Resource: inv.Resource, Names: []string{}, ProfileID: inv.ProfileID, Status: bundle.Status{ID: ids.New("deploy"), State: "queued"}}
	var hasRuntime, needsPython bool
	var pipelineBytes int64
	paths := map[string]bundle.File{}
	for _, m := range selected {
		d.Names = append(d.Names, m.Name+"@"+m.Version)
		for _, p := range m.Pipelines {
			if slices.Contains(d.Pipelines, p.Path) || len(d.Pipelines) >= maxPipelinesPerResource {
				return d, invalid("所选管线重复或超出单资源上限：%s", p.Path)
			}
			pipelineBytes += p.Size
			if pipelineBytes > 16<<20 {
				return d, invalid("管线定义合计超过 16 MiB")
			}
			d.Pipelines = append(d.Pipelines, p.Path)
		}
		for _, f := range m.Files {
			if bundle.RuntimePath(f.Path) || bundle.PluginName(f.Path) != "" {
				hasRuntime = hasRuntime || bundle.RuntimePath(f.Path)
				needsPython = needsPython || strings.HasSuffix(f.Path, ".whl")
			}
			key := strings.ToLower(f.Path)
			if old, ok := paths[key]; ok {
				if old.Path != f.Path || old.SHA256 != f.SHA256 || old.Size != 0 && f.Size != 0 && old.Size != f.Size {
					return d, invalid("资源包内存在同路径不同版本的文件")
				}
				continue
			}
			paths[key] = f
			d.Total += f.Size
		}
	}
	if needsPython && !hasRuntime && !inv.ExternalPython {
		return d, invalid("安装 wheel 需要同时分配便携运行时或配置本机 plugin_python")
	}
	return d, nil
}

func (a *API) SetCatalog(c *catalog.Catalog) { a.catalog = c }

func (a *API) catalogMirror(d bundle.Deployment) *model.ClientMonitor {
	now := time.Now()
	t := a.monitor.snapshot(d.Target, now)
	if t == nil || t.Stale || t.Sync == nil || t.Sync.ProfileID != d.ProfileID || t.Sync.Resource != d.Resource {
		return nil
	}
	for _, id := range t.Sync.AcceptFrom {
		if id == d.Target {
			continue
		}
		p := a.monitor.snapshot(id, now)
		if p == nil || p.Stale || p.Sync == nil || !p.Sync.ShareCache || p.Sync.ProfileID != d.ProfileID || !bundle.LAN(p.WorkerURL) {
			continue
		}
		if slices.ContainsFunc(d.Bundles, func(rev string) bool {
			return slices.Contains(p.Sync.Installed, rev)
		}) {
			return p
		}
	}
	return nil
}

func (a *API) handleCatalogBlob(w http.ResponseWriter, r *http.Request) {
	id, digest := r.PathValue("id"), r.PathValue("digest")
	if a.catalog == nil || !bundle.Digest.MatchString(digest) || !bundle.ValidRange(r.Header.Get("Range")) {
		http.NotFound(w, r)
		return
	}
	a.deployments.Lock()
	ticket := a.deployments.tickets[id]
	a.deployments.Unlock()
	if ticket == "" {
		http.NotFound(w, r)
		return
	}
	plans, err := a.store.Deployments(r.Context())
	if err != nil {
		a.handleError(w, err)
		return
	}
	for _, d := range plans {
		if d.ID == id && d.Active() {
			t := a.monitor.snapshot(d.Target, time.Now())
			if t != nil && !t.Stale && t.Sync != nil && t.Sync.Resource == d.Resource && t.Sync.ProfileID == d.ProfileID {
				_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(2 * time.Minute))
				a.catalog.Serve(w, r, d, ticket, digest)
				return
			}
		}
	}
	http.NotFound(w, r)
}

func (a *API) handleCancelDeployment(w http.ResponseWriter, r *http.Request) {
	a.deployments.Lock()
	defer a.deployments.Unlock()
	plans, err := a.store.Deployments(r.Context())
	if err != nil {
		a.handleError(w, err)
		return
	}
	for _, d := range plans {
		if d.ID != r.PathValue("id") {
			continue
		}
		if !d.Active() || d.State == "activating" {
			writeError(w, 409, "conflict", "任务已经结束或正在切换")
			return
		}
		d.State = "cancelled"
		d.Message = ""
		if err := a.store.SaveDeployment(r.Context(), d); err != nil {
			a.handleError(w, err)
			return
		}
		delete(a.deployments.tickets, d.ID)
		a.catalog.Release(d.ID)
		writeJSON(w, 200, d)
		return
	}
	writeError(w, 404, "not_found", "部署任务不存在")
}

// A cache request is not a grant. Only the target may advance the persisted
// plan to real file sizes and executable revisions; keep its original ID.
func (a *API) resolveCached(ctx context.Context, d *bundle.Deployment, inv *bundle.Inventory) (bool, error) {
	packs, err := a.catalog.Plan(d.CacheRefs)
	if err == nil && catalog.NeedsCache(packs) {
		return false, nil
	}
	var resolved bundle.Deployment
	if err == nil {
		resolved, err = newDeployment(d.Request, inv, packs)
	}
	if err != nil {
		d.State, d.Message = "failed", "缓存期间资源版本或部署条件已改变，请重新分配"
	} else {
		resolved.ID, resolved.Assigned = d.ID, d.Assigned
		resolved.AssignedRefs, resolved.CacheRefs = d.AssignedRefs, d.CacheRefs
		*d = resolved
	}
	if err := a.store.SaveDeployment(ctx, *d); err != nil {
		return false, err
	}
	if !d.Active() {
		a.catalog.Release(d.ID)
	}
	return d.Active(), nil
}

func (a *API) deploymentControl(ctx context.Context, mon model.ClientMonitor, ready, updating bool) (*bundle.Control, error) {
	if mon.Sync == nil || a.catalog == nil || mon.Sync.ProfileID != a.catalog.Profile().Digest() {
		return nil, nil
	}
	q := &a.deployments
	q.Lock()
	defer q.Unlock()
	var plans map[string]bundle.Deployment
	if mon.Sync.ShareCache {
		var err error
		plans, err = a.store.Deployments(ctx)
		if err != nil {
			return nil, err
		}
	} else {
		current, err := a.store.Deployment(ctx, mon.ClientID)
		if err != nil {
			return nil, err
		}
		plans = map[string]bundle.Deployment{mon.ClientID: current}
	}
	if q.tickets == nil {
		q.tickets = map[string]string{}
	}
	// Rebuild only the last acknowledged lock. A failed/cancelled change
	// must not strand a new disk or cause an unsuccessful repair to loop.
	d := plans[mon.ClientID]
	// Persist retirement before issuing another plan. A later rollback of
	// the profile must never revive a pending change or its download grant.
	if d.Active() && d.ProfileID != mon.Sync.ProfileID {
		d.State, d.Message = "cancelled", "中心执行配置已更改，已取消未完成的部署"
		if err := a.store.SaveDeployment(ctx, d); err != nil {
			return nil, err
		}
		delete(q.tickets, d.ID)
		a.catalog.Release(d.ID)
		plans[mon.ClientID] = d
	}
	if d.ProfileID != "" && d.Resource == mon.Sync.Resource && len(d.Assigned) > 0 &&
		!d.Active() && (d.State == "complete" || !d.Repair) && mon.Sync.Status == nil && !updating &&
		(d.ProfileID != mon.Sync.ProfileID || !bundle.SameIDs(d.AssignedIDs(), mon.Sync.Installed)) {
		req := bundle.Request{Target: d.Target, Bundles: d.AssignedIDs()}
		if packs, e := a.catalog.Select(req.Bundles); e == nil && len(packs) == len(req.Bundles) {
			if repair, e := newDeployment(req, mon.Sync, packs); e == nil {
				repair.Assigned, repair.Repair = d.Assigned, true
				repair.AssignedRefs, repair.CacheRefs = d.AssignedRefs, a.catalog.CacheRefs(packs)
				if err := a.store.SaveDeployment(ctx, repair); err != nil {
					return nil, err
				}
				plans[d.Target] = repair
			}
		}
	}
	var out bundle.Control
	for _, d := range plans {
		if !d.Active() || d.ProfileID != mon.Sync.ProfileID {
			continue
		}
		if len(d.CacheRefs) != 0 && len(d.Bundles) == 0 {
			if d.Target != mon.ClientID {
				continue
			}
			resolved, err := a.resolveCached(ctx, &d, mon.Sync)
			if err != nil {
				return nil, err
			}
			if !resolved {
				continue
			}
		}
		mirror := a.catalogMirror(d)
		if mon.ClientID != d.Target && (mirror == nil || mirror.ClientID != mon.ClientID) {
			continue
		}
		if q.tickets[d.ID] == "" {
			q.tickets[d.ID] = ids.New("grant")
		}
		ticket := q.tickets[d.ID]
		if mirror != nil && mon.ClientID == mirror.ClientID {
			out.Grants = append(out.Grants, bundle.Grant{Token: ticket, Target: d.Target, Bundles: d.Bundles})
			continue
		}
		old := d.Status
		inv := mon.Sync
		if st := inv.Status; st != nil && st.ID == d.ID {
			switch {
			case st.Done > d.Total, (st.State == "complete" || st.State == "draining") && st.Done != d.Total, st.State == "complete" && old.State != "activating":
				d.State, d.Message = "failed", "目标上报的部署进度或状态无效"
			default:
				d.Status = *st
			}
		} else if old.State == "activating" && inv.Status == nil {
			// A restart may follow an atomic switch but precede its ACK.
			if bundle.SameIDs(inv.Installed, d.Bundles) {
				d.State = "complete"
			} else {
				d.State = "queued"
			}
		}
		selected, err := a.catalog.Select(d.Bundles)
		switch {
		case inv.Resource != d.Resource:
			d.State = "failed"
			d.Message = "目标同步配置已改变"
		case d.State == "complete" && err != nil:
			// Cache rebuilds can outlive a Server restart. Reissue the exact
			// plan when ready and leave it cancellable if a version was removed.
			d.State, d.Message = "queued", "等待中心缓存就绪或重新分配指定版本"
		case d.State == "complete":
			if !inv.Ready {
				d.State, d.Message = "queued", "等待执行机重新验证已安装资源"
				break
			}
			if !bundle.SameIDs(inv.Installed, d.Bundles) {
				d.State = "failed"
				d.Message = "目标清单与分配版本不一致"
				break
			}
			for _, name := range d.Pipelines {
				if !slices.ContainsFunc(mon.Resources, func(r model.ClientResource) bool {
					return r.ID == inv.Resource && slices.Contains(r.Pipelines, name)
				}) {
					d.State = "failed"
					d.Message = "已安装，但中心未能启用管线：" + name
					break
				}
			}
		case d.State == "failed":
		case updating:
			d.State = "queued"
			d.Message = "等待 Client 更新"
		case err != nil:
			d.State = "queued"
			d.Message = "等待中心缓存就绪或重新分配指定版本"
		default:
			out.Pull = &bundle.Pull{Clear: d.Replace && len(selected) == 0, ID: d.ID, Resource: d.Resource, Token: ticket, Manifests: selected}
			if mirror != nil {
				out.Pull.Mirror = mirror.ClientID
				out.Pull.Endpoint = mirror.WorkerURL
			}
			if d.State == "draining" && ready {
				out.Activate = d.ID
				d.State = "activating"
			}
		}
		if d.State == "complete" {
			d.AssignedRefs, d.CacheRefs = d.CacheRefs, nil
			d.Assigned = make(map[string]string, len(selected))
			for _, m := range selected {
				d.Assigned[m.Name] = m.Revision
			}
		}
		if d.Status != old {
			if err := a.store.SaveDeployment(ctx, d); err != nil {
				return nil, err
			}
		}
		if !d.Active() {
			a.catalog.Release(d.ID)
			if d.State == "complete" {
				a.catalog.Release("assigned:" + d.Target)
			}
			delete(q.tickets, d.ID)
		}
	}
	return &out, nil
}
