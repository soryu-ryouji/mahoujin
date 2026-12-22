package catalog

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"mahoujin/contracts/bundle"
)

// Sort once before any downloads. A reference may point to a later TOML
// table, but cache publication always proceeds from dependencies to parents.
func dependencyOrder(packs []pack) ([]pack, error) {
	byName := make(map[string]pack, len(packs))
	for _, p := range packs {
		if _, ok := byName[p.Name]; ok {
			return nil, fmt.Errorf("资源包重复: %s", p.Name)
		}
		byName[p.Name] = p
	}
	var ordered []pack
	done := map[string]bool{}
	var visit func(pack, []string) error
	visit = func(p pack, path []string) error {
		if done[p.Name] {
			return nil
		}
		if i := slices.Index(path, p.Name); i >= 0 {
			return fmt.Errorf("资源包循环依赖：%s", strings.Join(append(path[i:], p.Name), " → "))
		}
		path = append(path, p.Name)
		for i, name := range p.DependsOn {
			dep, ok := byName[name]
			if !ok || slices.Contains(p.DependsOn[:i], name) {
				return fmt.Errorf("资源包 %s 的依赖 %q 未定义或重复", p.Name, name)
			}
			if err := visit(dep, path); err != nil {
				return err
			}
		}
		done[p.Name] = true
		ordered = append(ordered, p)
		return nil
	}
	for _, p := range packs {
		if err := visit(p, nil); err != nil {
			return nil, err
		}
	}
	return ordered, nil
}

// Pin resolved revisions, not names. Updating a dependency changes the
// revision of every parent, even if its own files and version are unchanged.
func (p pack) dependencyIDs(available map[string]bundle.Manifest) ([]string, string) {
	var ids []string
	for _, name := range p.DependsOn {
		m, ok := available[name]
		if !ok {
			return nil, name
		}
		ids = append(ids, m.Revision)
	}
	return ids, ""
}

// Select expands requested roots into one dependency-first plan. The same
// path handles UI/API roots and already expanded plans after a reconnect.
func (c *Catalog) Select(ids []string) ([]bundle.Manifest, error) {
	// Blob requests use this path for each chunk; skip UI metadata.
	byID := map[string]bundle.Manifest{}
	if c != nil {
		c.mu.RLock()
		for _, m := range c.ready {
			byID[m.Revision] = m
		}
		c.mu.RUnlock()
	}
	return expand(ids, byID)
}

func expand(ids []string, byID map[string]bundle.Manifest) ([]bundle.Manifest, error) {
	var out []bundle.Manifest
	seen := map[string]bool{}
	var add func(string) bool
	add = func(id string) bool {
		if seen[id] {
			return true
		}
		m, ok := byID[id]
		if !ok {
			return false
		}
		for _, dep := range m.DependsOn {
			if !add(dep) {
				return false
			}
		}
		seen[id] = true
		out = append(out, m)
		return true
	}
	for i, id := range ids {
		if slices.Contains(ids[:i], id) || !add(id) {
			return nil, errors.New("Server 资源包或依赖未缓存、重复或版本不符")
		}
	}
	return out, nil
}
