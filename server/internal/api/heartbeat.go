package api

import (
	"crypto/sha256"
	"net/http"
	"strings"
	"time"

	"mahoujin/contracts/bundle"
	"mahoujin/server/internal/model"
)

// A heartbeat reports status only. The only place where a client becomes
// a schedulable resource is this projection of the Server's assignment.
func (a *API) handleClientHeartbeat(w http.ResponseWriter, r *http.Request) {
	var h model.ClientHeartbeat
	if err := decodeJSON(w, r, &h); err != nil {
		a.handleError(w, err)
		return
	}
	h.ClientID = strings.TrimSpace(h.ClientID)
	if !namePattern.MatchString(h.ClientID) || !namePattern.MatchString(h.HostID) {
		a.handleError(w, invalid("Client 只上报身份与状态，不接受本机资源或管线"))
		return
	}
	// Serialize projection, persistence and ACK processing for this identity.
	stripe := sha256.Sum256([]byte(h.ClientID))
	lock := &a.clientLocks[int(stripe[0])%len(a.clientLocks)]
	lock.Lock()
	defer lock.Unlock()
	if h.Sync == nil && h.Hello == "" && h.Proof == "" {
		// A metrics-only probe cannot retire an authenticated, live worker.
		if current := a.monitor.snapshot(h.ClientID, time.Now()); current != nil && current.Sync != nil && !current.Stale {
			writeError(w, http.StatusConflict, "agent_active", "该 Client 正在同步，监控心跳不能替换在线执行节点")
			return
		}
		a.applyHeartbeat(w, r, h, nil, false)
		return
	}
	if !bundle.Digest.MatchString(h.Hello) {
		a.handleError(w, invalid("Client 请求缺少有效的随机挑战"))
		return
	}
	if a.catalog == nil {
		reload := h.Sync != nil
		h.Sync = nil
		a.applyHeartbeat(w, r, h, nil, reload)
		return
	}
	if !a.catalog.VerifyReport(h.ClientID, h.HostID, h.WorkerURL, h.Hello, h.Sync, h.Proof) {
		writeError(w, http.StatusForbidden, "invalid_report", "Client 状态签名无效，请核对同步密钥")
		return
	}
	d, err := a.store.Deployment(r.Context(), h.ClientID)
	if err != nil {
		a.handleError(w, err)
		return
	}
	if h.Sync == nil {
		b := a.catalog.Bootstrap(h.ClientID, h.Hello, d)
		a.applyHeartbeat(w, r, h, &b, false)
		return
	}
	inv := h.Sync
	p := a.catalog.Profile()
	if !inv.Valid() || inv.TrustedCode && !a.catalog.SignsCode() {
		a.handleError(w, invalid("无效的执行状态或已安装版本清单"))
		return
	}
	if inv.ProfileID != p.Digest() || inv.Resource != p.ID {
		// Retire the old binding and let outstanding work finish before
		// restarting the worker with the new signed profile.
		h.Sync = nil
		a.applyHeartbeat(w, r, h, nil, true)
		return
	}
	resource := model.ClientResource{ID: p.ID, Name: p.Name, Provider: model.ProviderComfyUI, Capacity: 1, Binding: inv.Binding,
		Capability: model.Capability{ID: model.ProviderComfyUI, Label: "ComfyUI", Target: "host", FileUpload: p.AllowUpload}}
	for _, kind := range p.Kinds {
		resource.Capability.Kinds = append(resource.Capability.Kinds, model.PipelineKind(kind))
	}
	if d.Resource == p.ID && d.ProfileID == inv.ProfileID && inv.Ready {
		ids := d.AssignedIDs()
		// An activation ACK is accepted only after the server issued the
		// drain grant. Nil status covers restart after committing active.json.
		st := inv.Status
		if d.State == "activating" && bundle.SameIDs(inv.Installed, d.Bundles) && (st == nil || (st.ID == d.ID && st.State == "complete" && st.Done == d.Total && st.Reused <= d.Total)) {
			ids = d.Bundles
		}
		if len(ids) > 0 && bundle.SameIDs(ids, inv.Installed) {
			pubs, err := a.catalog.Publications(ids, inv.TrustedCode)
			if err == nil {
				resource.Publications = pubs
				resource.Enabled = len(pubs) > 0
			}
		}
	}
	h.Resources = []model.ClientResource{resource}
	a.applyHeartbeat(w, r, h, nil, false)
}
