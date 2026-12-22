package catalog

import (
	"crypto/hmac"
	"errors"
	"fmt"
	"slices"

	"mahoujin/contracts/bundle"
	"mahoujin/contracts/model"
)

func (c *Catalog) SignsCode() bool { return len(c.signingKey) != 0 }

func (c *Catalog) Profile() bundle.Profile { return c.cfg.Profile }

func (c *Catalog) VerifyReport(client, host, worker, nonce string, inv *bundle.Inventory, proof string) bool {
	return hmac.Equal([]byte(proof), []byte(bundle.ReportProof(c.key, client, host, worker, nonce, inv)))
}

func (c *Catalog) SignControl(ctl *bundle.Control, client, nonce string) {
	ctl.Proof = ctl.Sign(c.key, client, nonce)
	ctl.Signature = bundle.SignProof(c.signingKey, ctl.Proof)
}

func (c *Catalog) Bootstrap(client, nonce string, d bundle.Deployment) bundle.Bootstrap {
	b := bundle.Bootstrap{Profile: c.Profile()}
	if d.Target == client && d.Resource == b.Profile.ID && d.ProfileID == b.Profile.Digest() {
		// Even a previously signed local runtime must not be launched on a
		// fresh handshake if its lock is no longer in the current catalog.
		if ids := d.AssignedIDs(); c.hasLock(ids) {
			b.Assigned = ids
		}
		if d.State == "activating" && c.hasLock(d.Bundles) {
			b.Activating = d.Bundles
		}
	}
	b.Proof = b.Sign(c.key, client, nonce)
	b.Signature = bundle.SignProof(c.signingKey, b.Proof)
	return b
}

func (c *Catalog) hasLock(ids []string) bool {
	packs, err := c.Select(ids)
	return err == nil && len(packs) == len(ids)
}

// Merge by name at the authority, never by trusting the client's inventory.
// Include the entire previously confirmed lock in incremental plans so that
// a new machine or an empty cache can reproduce the same build.
func (c *Catalog) Merge(old map[string]string, add []bundle.Manifest) ([]bundle.Manifest, error) {
	names := map[string]bool{}
	var ids []string
	for _, m := range add {
		names[m.Name] = true
		ids = append(ids, m.Revision)
	}
	var keep []string
	for name, id := range old {
		if !names[name] {
			keep = append(keep, id)
		}
	}
	slices.Sort(keep)
	out, err := c.Select(append(ids, keep...))
	if err != nil {
		return nil, errors.New("旧分配中有版本未就绪，请同批选择受影响的上层包，或明确替换整个分配")
	}
	return out, nil
}

// Only resolve a complete, exact lock. The bodies originate in the catalog,
// never in a heartbeat. The canonical definitions are immutable after Load.
func (c *Catalog) Publications(ids []string, trustedCode bool) ([]model.Publication, error) {
	packs, err := c.Select(ids)
	if err != nil || len(packs) != len(ids) {
		return nil, errors.New("已分配版本或其依赖尚未就绪")
	}
	var pubs []model.Publication
	for _, m := range packs {
		if !trustedCode && slices.ContainsFunc(m.Files, func(f bundle.File) bool {
			return bundle.RuntimePath(f.Path) || bundle.PluginName(f.Path) != ""
		}) {
			return nil, errors.New("执行机未信任中心签名公钥")
		}
		for _, p := range m.Pipelines {
			entry, ok := c.pipelines[p.SHA256]
			if !ok || entry.definition.Name != p.Path {
				return nil, fmt.Errorf("目录中缺少管线 %s", p.Path)
			}
			pubs = append(pubs, model.Publication{Name: p.Path, Digest: p.SHA256, Definition: entry.definition})
		}
	}
	return pubs, nil
}
