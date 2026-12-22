package scheduler

import (
	"context"
	"encoding/json"
	"time"

	wire "mahoujin/contracts/provider"
	"mahoujin/server/internal/model"
)

// Snapshots live only as long as the current attempt in s.active. Never write
// sampler ticks to SQLite or let them change job status / scheduling decisions.
func (s *Scheduler) setProgress(id string, p model.JobProgress) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if active, ok := s.active[id]; ok {
		p.UpdatedAt = time.Now()
		active.progress = p
		s.active[id] = active
	}
}

func (s *Scheduler) Progress(id string) *model.JobProgress {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.active[id].progress
	if p.Stage == "" {
		return nil
	}
	return &p
}

func (s *Scheduler) observeWait(ctx context.Context, id string, pipeline model.Pipeline) context.Context {
	// Resolve names from the pinned definition, not the current catalog or
	// arbitrary upstream event text. Dynamic nodes can still show their ID.
	var config struct {
		Workflow map[string]struct {
			Class string `json:"class_type"`
		} `json:"workflow"`
	}
	if pipeline.Provider == model.ProviderComfyUI {
		_ = json.Unmarshal(pipeline.Config, &config)
	}
	s.setProgress(id, model.JobProgress{Stage: "waiting"})
	return wire.WithProgress(ctx, id, func(p wire.Progress) {
		if p == (wire.Progress{}) {
			s.setProgress(id, model.JobProgress{Stage: "waiting"})
			return
		}
		s.setProgress(id, model.JobProgress{
			Stage: "executing", Node: p.Node, NodeType: config.Workflow[p.Node].Class,
			Value: p.Value, Max: p.Max,
		})
	})
}
