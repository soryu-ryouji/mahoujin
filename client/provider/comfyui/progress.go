package comfyui

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"mahoujin/contracts/model"
	"mahoujin/contracts/provider"
)

// Reuse the client_id sent to /prompt, also when resuming a submitted job.
// The socket is advisory: only /history and /queue decide the outcome. Keep
// just the latest snapshot so previews and fast samplers cannot flood wait.
func (c *Client) watchProgress(ctx context.Context, node model.Node, jobID, promptID string, latest *atomic.Pointer[provider.Progress]) {
	address := endpoint(node, "/ws?clientId="+url.QueryEscape(jobID))
	for ctx.Err() == nil {
		dialCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		conn, res, err := websocket.Dial(dialCtx, address, &websocket.DialOptions{HTTPClient: c.httpClient()})
		cancel()
		if err == nil {
			readProgress(ctx, conn, promptID, latest)
			conn.CloseNow()
		} else if res != nil && res.StatusCode < http.StatusInternalServerError {
			return // e.g. an upstream without /ws support
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(3 * time.Second):
			latest.Store(&provider.Progress{})
		}
	}
}

func readProgress(ctx context.Context, conn *websocket.Conn, promptID string, latest *atomic.Pointer[provider.Progress]) {
	conn.SetReadLimit(16 << 20)
	var current provider.Progress
	for {
		kind, reader, err := conn.Reader(ctx)
		if err != nil {
			return
		}
		if kind != websocket.MessageText {
			if _, err := io.Copy(io.Discard, reader); err != nil {
				return
			}
			continue
		}
		raw, err := io.ReadAll(io.LimitReader(reader, (1<<20)+1))
		if err != nil || len(raw) > 1<<20 {
			return
		}
		if next, ok := parseProgress(raw, promptID, current); ok && next != current {
			current = next
			latest.Store(&next)
		}
	}
}

func parseProgress(raw []byte, promptID string, current provider.Progress) (provider.Progress, bool) {
	var event struct {
		Type string `json:"type"`
		Data struct {
			PromptID string   `json:"prompt_id"`
			Node     string   `json:"node"`
			Value    *float64 `json:"value"`
			Max      float64  `json:"max"`
		} `json:"data"`
	}
	if json.Unmarshal(raw, &event) != nil {
		return provider.Progress{}, false
	}
	d := event.Data
	// On reconnect ComfyUI replays just {node} to this job's own socket.
	if d.PromptID != promptID && !(event.Type == "executing" && d.PromptID == "" && d.Node != "") {
		return provider.Progress{}, false
	}
	p := provider.Progress{Node: d.Node}
	switch event.Type {
	case "executing": // Switching nodes invalidates the previous step count.
	case "progress":
		if d.Value == nil || d.Max <= 0 {
			return p, false
		}
		if p.Node == "" {
			p.Node = current.Node
		}
		p.Value, p.Max = *d.Value, d.Max
	default:
		return p, false
	}
	return p, p.Valid()
}
