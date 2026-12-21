package transport

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"mahoujin/client/internal/heartbeat"
	"mahoujin/contracts/bundle"
	"mahoujin/contracts/release"
)

// HeartbeatResult is the server acknowledgement. Warnings explain resources the
// server accepted but cannot schedule yet, such as conflicting pipeline definitions.
type HeartbeatResult struct {
	Bootstrap    *bundle.Bootstrap `json:"bootstrap,omitempty"`
	Sync         *bundle.Control   `json:"sync,omitempty"`
	Update       *release.Manifest `json:"update,omitempty"`
	RestartReady bool              `json:"restartReady"`
	Warnings     []string          `json:"warnings"`
}

func PostHeartbeat(ctx context.Context, client *http.Client, serverURL, token string, payload heartbeat.Payload) (HeartbeatResult, error) {
	var result HeartbeatResult
	body, err := json.Marshal(payload)
	if err != nil {
		return result, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, serverURL+bundle.HeartbeatPath, bytes.NewReader(body))
	if err != nil {
		return result, err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+token)
	response, err := client.Do(request)
	if err != nil {
		return result, err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		var problem struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.NewDecoder(io.LimitReader(response.Body, 8192)).Decode(&problem) == nil && problem.Error.Message != "" {
			return result, fmt.Errorf("Server HTTP %s：%s", response.Status, strings.TrimSpace(problem.Error.Message))
		}
		return result, fmt.Errorf("Server HTTP %s", response.Status)
	}
	// Selected catalog manifests may exceed 1 MiB for large inventories.
	// The response never contains model or workflow bytes.
	limit := int64(1 << 20)
	if payload.Sync != nil {
		limit = 16 << 20
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, limit)).Decode(&result); err != nil && err != io.EOF {
		return result, fmt.Errorf("解析心跳响应: %w", err)
	}
	return result, nil
}
