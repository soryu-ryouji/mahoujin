package catalog

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"

	"mahoujin/contracts/bundle"
)

// Templates pin the entire dependency graph, including file digests, but not
// downloaded sizes. Use a separate namespace from executable v1 revisions.
const cachePrefix = "cache:"

func (c *Catalog) choicesLocked() []bundle.Manifest {
	byName := make(map[string]bundle.Manifest)
	out := make([]bundle.Manifest, 0, len(c.templates))
	for i, tpl := range c.templates {
		m, ok := c.ready[tpl.Name]
		if !ok {
			m = tpl
			m.Revision, m.Checksum = cachePrefix+tpl.Revision, ""
			m.DependsOn, _ = c.cfg.bundles[i].dependencyIDs(byName)
			m.Files = slices.Clone(tpl.Files)
			for j := range m.Files {
				m.Files[j].Size = 0 // unknown, not the one-byte validation placeholder
			}
		}
		byName[m.Name] = m
		out = append(out, m)
	}
	return out
}

// Plan is only for administrator requests. Select remains ready-only for
// bootstrap, download grants, execution and publication.
func (c *Catalog) Plan(ids []string) ([]bundle.Manifest, error) {
	if c.wake == nil {
		return c.Select(ids)
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	byID := make(map[string]bundle.Manifest)
	for i, m := range c.choicesLocked() {
		byID[m.Revision] = m
		byID[cachePrefix+c.templates[i].Revision] = m
	}
	canonical := make([]string, len(ids))
	for i, id := range ids {
		m, ok := byID[id]
		if !ok {
			return nil, errors.New("资源包版本已变化，请刷新目录后重新选择")
		}
		canonical[i] = m.Revision
	}
	return expand(canonical, byID)
}

func NeedsCache(packs []bundle.Manifest) bool {
	return slices.ContainsFunc(packs, func(m bundle.Manifest) bool { return strings.HasPrefix(m.Revision, cachePrefix) })
}

// Persist the complete template lock. If a file disappears, its size (and
// hence the executable revision) cannot be reconstructed until re-downloaded.
func (c *Catalog) CacheRefs(packs []bundle.Manifest) []string {
	if c.wake == nil {
		return nil
	}
	var refs []string
	for _, tpl := range c.templates {
		if slices.ContainsFunc(packs, func(m bundle.Manifest) bool { return m.Name == tpl.Name }) {
			refs = append(refs, cachePrefix+tpl.Revision)
		}
	}
	return refs
}

// One download per package. A manual prefetch (empty owner) or any other
// interested target keeps a shared download alive after a cancellation.
func (c *Catalog) Request(owner string, packs []bundle.Manifest) {
	if c.wake == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, m := range packs {
		if _, ready := c.ready[m.Name]; ready {
			continue
		}
		if c.wanted[m.Name] == nil {
			c.wanted[m.Name] = make(map[string]bool)
			c.pending[m.Name] = "等待缓存"
			select {
			case c.wake <- struct{}{}:
			default:
			}
		}
		c.wanted[m.Name][owner] = true
	}
}

func (c *Catalog) Release(owner string) {
	if c == nil || owner == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for name, owners := range c.wanted {
		delete(owners, owner)
		if len(owners) == 0 {
			delete(c.wanted, name)
			delete(c.pending, name)
			if c.fetching == name {
				c.cancel()
			}
		}
	}
}

// Never re-fetch a different build just because it has the same package
// name. Older plans without template locks can still reuse local files.
func (c *Catalog) Restore(plans map[string]bundle.Deployment) {
	for _, d := range plans {
		if d.Resource != c.Profile().ID {
			continue
		}
		if len(d.AssignedRefs) > 0 {
			if packs, err := c.Plan(d.AssignedRefs); err == nil {
				c.Request("assigned:"+d.Target, packs)
			}
		}
		if d.Active() && d.ProfileID == c.Profile().Digest() && len(d.CacheRefs) > 0 {
			if packs, err := c.Plan(d.CacheRefs); err == nil {
				c.Request(d.ID, packs)
			}
		}
	}
}

func (c *Catalog) localSize(ctx context.Context, s source) (int64, error) {
	root, err := os.OpenRoot(c.dir)
	if err != nil {
		return 0, err
	}
	defer root.Close()
	info, err := c.verify(ctx, root, s.Path, s.SHA256)
	if err != nil {
		return 0, err
	}
	return c.remember(root, s.Path, info), nil
}
