package provider

import (
	"context"
	"fmt"
	"slices"
	"strings"

	wire "mahoujin/contracts/provider"
	"mahoujin/server/internal/model"
)

const Host = wire.Host
const Slots = wire.Slots

type RemoteArtifact = wire.RemoteArtifact
type Provider = wire.Provider
type Discoverer = wire.Discoverer
type FileUploader = wire.FileUploader
type Descriptor = wire.Descriptor
type Definition = wire.Definition
type Request = wire.Request
type Response = wire.Response

var Safe = wire.Safe
var IsSafe = wire.IsSafe
var IsRetryable = wire.IsRetryable
var IsRemoteStatus = wire.IsRemoteStatus

type NodeSource interface {
	ListNodes(context.Context) ([]model.Node, error)
}

type Registry struct {
	entries map[model.Provider]Definition
	nodes   NodeSource
	remote  *Remote
}

func NewRemoteRegistry(token string, nodes NodeSource) *Registry {
	return &Registry{nodes: nodes, remote: &Remote{http: NewWorkerHTTPClient(token)}}
}

func (r *Registry) catalog(ctx context.Context) (map[model.Provider]Definition, error) {
	if r.remote == nil {
		return r.entries, nil
	}
	result := map[model.Provider]Definition{}
	nodes, err := r.nodes.ListNodes(ctx)
	if err != nil {
		return nil, err
	}
	for _, n := range nodes {
		if !n.Enabled || n.Binding == "" {
			continue
		}
		d, ok := result[n.Provider]
		if !ok {
			d = Definition{Descriptor: n.Capability, Driver: r.remote}
		} else {
			for _, k := range n.Capability.Kinds {
				if !slices.Contains(d.Kinds, k) {
					d.Kinds = append(d.Kinds, k)
				}
			}
			d.FileUpload = d.FileUpload || n.Capability.FileUpload
			d.Discovery = d.Discovery || n.Capability.Discovery
		}
		result[n.Provider] = d
	}
	return result, nil
}

func (r *Registry) Capability(n model.Node) Descriptor {
	if r.remote != nil {
		return n.Capability
	}
	return r.entries[n.Provider].Descriptor
}

// NewRegistry accepts in-process test doubles. Production uses NewRemoteRegistry.
func NewRegistry(defs ...Definition) *Registry {
	r := &Registry{entries: map[model.Provider]Definition{}}
	for _, d := range defs {
		_, exists := r.entries[d.ID]
		if exists || d.Driver == nil || d.ID == "" || len(d.Kinds) == 0 || d.ValidateConfig == nil || (d.Target != Host && d.Target != Slots) {
			panic(fmt.Sprintf("invalid provider definition: %s", d.ID))
		}
		_, d.Discovery = d.Driver.(Discoverer)
		_, d.FileUpload = d.Driver.(FileUploader)
		r.entries[d.ID] = d
	}
	return r
}

// Match a single resource. A union of capabilities from different
// Clients cannot satisfy one job. Busy resources may still queue work.
func (r *Registry) Accepts(ctx context.Context, p model.Pipeline, upload bool) (Definition, bool, error) {
	if r.remote == nil {
		d, ok := r.entries[p.Provider]
		return d, ok, nil
	}
	nodes, err := r.nodes.ListNodes(ctx)
	if err != nil {
		return Definition{}, false, err
	}
	for _, n := range nodes {
		if model.Supports(n, p.Provider, p.Name, p.Kind, upload) {
			return Definition{Descriptor: n.Capability, Driver: r.remote}, true, nil
		}
	}
	return Definition{}, false, nil
}

func (r *Registry) Get(id model.Provider) (Provider, error) {
	if r.remote != nil {
		return r.remote, nil
	}
	d, ok := r.entries[id]
	if !ok {
		return nil, fmt.Errorf("不支持的 Provider: %s", id)
	}
	return d.Driver, nil
}

func (r *Registry) List(ctx context.Context) ([]Descriptor, error) {
	entries, err := r.catalog(ctx)
	if err != nil {
		return nil, err
	}
	items := make([]Descriptor, 0, len(entries))
	for _, d := range entries {
		items = append(items, d.Descriptor)
	}
	slices.SortFunc(items, func(a, b Descriptor) int { return strings.Compare(string(a.ID), string(b.ID)) })
	return items, nil
}
