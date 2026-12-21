package api

import (
	"context"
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

func (a *API) source(req bundle.Request) (*model.ClientMonitor, []bundle.Manifest, error) {
	if req.Source == bundle.Server {
		packs, err := a.catalog.Select(req.Bundles)
		if err != nil {
			return nil, nil, invalid("%s", err)
		}
		return &model.ClientMonitor{ClientID: bundle.Server}, packs, nil
	}
	s := a.monitor.snapshot(req.Source, time.Now())
	if s == nil || s.Stale || s.Sync == nil || !bundle.LAN(s.WorkerURL) {
		return nil, nil, invalid("源 Client 未上线或没有可直连的局域网 worker 地址")
	}
	var selected []bundle.Manifest
	for i, id := range req.Bundles {
		j := slices.IndexFunc(s.Sync.Offers, func(m bundle.Manifest) bool { return m.Revision == id })
		if j < 0 || slices.Contains(req.Bundles[:i], id) {
			return nil, nil, invalid("资源包不存在、重复或版本已变更")
		}
		// A same-name conflict excludes the source publication from the
		// scheduler. Never propagate that rejected definition to more peers.
		for _, f := range s.Sync.Offers[j].Pipelines {
			if !slices.ContainsFunc(s.Resources, func(r model.ClientResource) bool {
				return r.ID == s.Sync.Resource && slices.Contains(r.Pipelines, f.Path)
			}) {
				return nil, nil, invalid("资源包包含未发布或冲突的管线")
			}
		}
		selected = append(selected, s.Sync.Offers[j])
	}
	return s, selected, nil
}

func (a *API) handleDeploy(w http.ResponseWriter, r *http.Request) {
	var req bundle.Request
	if err := decodeJSON(w, r, &req); err != nil {
		a.handleError(w, err)
		return
	}
	if req.Source == req.Target || len(req.Bundles) == 0 || len(req.Bundles) > 32 {
		a.handleError(w, invalid("需要不同的源和目标 Client，选择 1–32 个资源包"))
		return
	}
	t := a.monitor.snapshot(req.Target, time.Now())
	if t == nil || t.Stale || t.Sync == nil {
		a.handleError(w, invalid("目标未上线或未开启同步"))
		return
	}
	var selected []bundle.Manifest
	// The local trust list is also the administrator's preference order.
	// Pin a single source that can supply every requested revision.
	sources := t.Sync.AcceptFrom
	if t.Sync.AcceptServer {
		sources = append([]string{bundle.Server}, sources...)
	}
	for _, id := range sources {
		if id == req.Target || (req.Source != "" && req.Source != id) {
			continue
		}
		candidate := req
		candidate.Source = id
		_, packs, err := a.source(candidate)
		if err == nil {
			req, selected = candidate, packs
			break
		}
		if req.Source != "" {
			a.handleError(w, err)
			return
		}
	}
	if len(selected) == 0 {
		a.handleError(w, invalid("没有能提供全部所选版本的受信任在线源"))
		return
	}
	d, err := newDeployment(req, t.Sync, selected)
	if err != nil {
		a.handleError(w, err)
		return
	}
	a.deployments.Lock()
	defer a.deployments.Unlock()
	plans, err := a.store.Deployments(r.Context())
	if err != nil {
		a.handleError(w, err)
		return
	}
	if old, ok := plans[d.Target]; ok && old.Active() {
		writeError(w, 409, "deploying", "目标已有部署任务")
		return
	}
	if err := a.store.SaveDeployment(r.Context(), d); err != nil {
		a.handleError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, d)
}

func newDeployment(req bundle.Request, inv *bundle.Inventory, selected []bundle.Manifest) (bundle.Deployment, error) {
	d := bundle.Deployment{Request: req, Resource: inv.Resource, Status: bundle.Status{ID: ids.New("deploy"), State: "queued"}}
	paths := map[string]bundle.File{}
	for _, m := range selected {
		d.Names = append(d.Names, m.Name+"@"+m.Version)
		if (req.Source != bundle.Server && len(m.Plugins()) != 0) || !inv.PluginPins.Allows(m) {
			return d, invalid("目标未授权资源包 %s 的插件或 Python 依赖，请核对 plugin_pins", m.Name)
		}
		for _, p := range m.Pipelines {
			if slices.Contains(d.Pipelines, p.Path) || len(d.Pipelines) >= maxPipelinesPerResource {
				return d, invalid("所选管线重复或超出单资源上限：%s", p.Path)
			}
			d.Pipelines = append(d.Pipelines, p.Path)
		}
		for _, f := range m.Files {
			if bundle.RuntimePath(f.Path) && (req.Source != bundle.Server || inv.RuntimeSHA256 != f.SHA256) {
				return d, invalid("目标未授权该运行时 SHA-256")
			}
			key := strings.ToLower(f.Path)
			if old, ok := paths[key]; ok {
				if old != f {
					return d, invalid("资源包内存在同路径不同版本的文件")
				}
				continue
			}
			paths[key] = f
			d.Total += f.Size
		}
	}
	return d, nil
}

func (a *API) SetCatalog(c *catalog.Catalog) { a.catalog = c }

func (a *API) catalogMirror(d bundle.Deployment) *model.ClientMonitor {
	now := time.Now()
	t := a.monitor.snapshot(d.Target, now)
	if t == nil || t.Stale || t.Sync == nil || !t.Sync.AcceptServer || t.Sync.Resource != d.Resource {
		return nil
	}
	for _, id := range t.Sync.AcceptFrom {
		if id == d.Target {
			continue
		}
		p := a.monitor.snapshot(id, now)
		if p == nil || p.Stale || p.Sync == nil || !bundle.LAN(p.WorkerURL) {
			continue
		}
		if slices.ContainsFunc(d.Bundles, func(rev string) bool {
			return p.Sync.ShareCache && slices.Contains(p.Sync.Installed, rev) || slices.ContainsFunc(p.Sync.Offers, func(m bundle.Manifest) bool { return m.Revision == rev })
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
		if d.ID == id && d.Source == bundle.Server && d.Active() {
			t := a.monitor.snapshot(d.Target, time.Now())
			if t != nil && !t.Stale && t.Sync != nil && t.Sync.Resource == d.Resource && t.Sync.AcceptServer {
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
		writeJSON(w, 200, d)
		return
	}
	writeError(w, 404, "not_found", "部署任务不存在")
}

func (a *API) deploymentControl(ctx context.Context, mon model.ClientMonitor, ready, updating bool) (*bundle.Control, error) {
	if mon.Sync == nil {
		return nil, nil
	}
	q := &a.deployments
	q.Lock()
	defer q.Unlock()
	plans, err := a.store.Deployments(ctx)
	if err != nil {
		return nil, err
	}
	if q.tickets == nil {
		q.tickets = map[string]string{}
	}
	// Only seed a new target once. Never re-create a cancelled or failed
	// plan on each heartbeat. Later updates are explicit admin operations.
	if _, exists := plans[mon.ClientID]; !exists && mon.Sync.AcceptServer && len(mon.Sync.Installed) == 0 {
		if revisions := a.catalog.Initial(mon.ClientID); len(revisions) > 0 {
			req := bundle.Request{Source: bundle.Server, Target: mon.ClientID, Bundles: revisions}
			packs, err := a.catalog.Select(revisions)
			if err != nil {
				return nil, err
			}
			d, err := newDeployment(req, mon.Sync, packs)
			if err != nil {
				d.State = "failed"
				d.Message = err.Error()
			}
			if err = a.store.SaveDeployment(ctx, d); err != nil {
				return nil, err
			}
			plans[d.Target] = d
		}
	}
	var out bundle.Control
	for _, d := range plans {
		if !d.Active() {
			continue
		}
		var mirror *model.ClientMonitor
		if d.Source == bundle.Server {
			mirror = a.catalogMirror(d)
		}
		if mon.ClientID != d.Source && mon.ClientID != d.Target && (mirror == nil || mirror.ClientID != mon.ClientID) {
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
		if mon.ClientID == d.Source {
			target := a.monitor.snapshot(d.Target, time.Now())
			if target != nil && !target.Stale && target.Sync != nil && target.Sync.Resource == d.Resource && slices.Contains(target.Sync.AcceptFrom, d.Source) {
				out.Grants = append(out.Grants, bundle.Grant{Token: ticket, Target: d.Target, Bundles: d.Bundles})
			}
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
			// A restart can occur after writing active.json but before the
			// completion heartbeat. Do not require a now-offline source again.
			d.State = "complete"
			for _, id := range d.Bundles {
				if !slices.Contains(inv.Installed, id) {
					d.State = "queued"
					break
				}
			}
		}
		source, selected, err := a.source(d.Request)
		switch {
		case inv.Resource != d.Resource || !(d.Source == bundle.Server && inv.AcceptServer || slices.Contains(inv.AcceptFrom, d.Source)):
			d.State = "failed"
			d.Message = "目标同步配置已改变"
		case d.State == "complete":
			for _, name := range d.Pipelines {
				if !slices.ContainsFunc(mon.Resources, func(r model.ClientResource) bool {
					return r.ID == inv.Resource && slices.Contains(r.Pipelines, name)
				}) {
					d.State = "failed"
					d.Message = "已安装，但目标未成功发布管线：" + name
					break
				}
			}
			for _, id := range d.Bundles {
				if !slices.Contains(inv.Installed, id) {
					d.State = "failed"
					d.Message = "目标未确认安装清单"
					break
				}
			}
		case d.State == "failed":
		case updating:
			d.State = "queued"
			d.Message = "等待 Client 更新"
		case err != nil:
			d.State = "queued"
			d.Message = "等待源节点或指定版本上线"
		default:
			out.Pull = &bundle.Pull{ID: d.ID, Source: d.Source, Resource: d.Resource, Endpoint: source.WorkerURL, Token: ticket, Manifests: selected}
			if mirror != nil {
				out.Pull.Mirror = mirror.ClientID
				out.Pull.Endpoint = mirror.WorkerURL
			}
			if d.State == "draining" && ready {
				out.Activate = d.ID
				d.State = "activating"
			}
		}
		if d.Status != old {
			if err := a.store.SaveDeployment(ctx, d); err != nil {
				return nil, err
			}
		}
		if !d.Active() {
			delete(q.tickets, d.ID)
		}
	}
	return &out, nil
}
