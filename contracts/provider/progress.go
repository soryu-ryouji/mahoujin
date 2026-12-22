package provider

import (
	"context"
	"strings"
)

// Progress describes the current workflow node, not the entire job. Max == 0
// means the node has no step count. An empty snapshot clears old step data.
type Progress struct {
	Node  string  `json:"node,omitempty"`
	Value float64 `json:"value"`
	Max   float64 `json:"max"`
}

func (p Progress) Valid() bool {
	return len(p.Node) <= 128 && !strings.ContainsAny(p.Node, "\r\n\x00") &&
		p.Value >= 0 && p.Value <= p.Max && p.Max <= 1e12
}

// Wait can optionally report snapshots. The observer is scoped to one Wait
// call and must not be called concurrently or after Wait returns.
type progressKey struct{}
type observer struct {
	jobID  string
	report func(Progress)
}

func WithProgress(ctx context.Context, jobID string, report func(Progress)) context.Context {
	return context.WithValue(ctx, progressKey{}, observer{jobID, report})
}

func ProgressObserver(ctx context.Context) (string, func(Progress)) {
	o, _ := ctx.Value(progressKey{}).(observer)
	return o.jobID, o.report
}

// Only a negotiated wait may stream snapshots. Exactly one result ends the
// stream, including for errors; EOF on its own never means success.
const WaitStream = "application/x-ndjson"

type WaitEvent struct {
	Progress *Progress `json:"progress,omitempty"`
	Result   *Response `json:"result,omitempty"`
}
