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
)

// HeartbeatResult is the server acknowledgement. Warnings explain resources the
// server accepted but cannot schedule yet, such as unknown pipeline names.
type HeartbeatResult struct {
	Warnings []string `json:"warnings"`
}

func PostHeartbeat(ctx context.Context, client *http.Client, serverURL, token string, payload heartbeat.Payload) (HeartbeatResult, error) {
	var result HeartbeatResult
	body, err := json.Marshal(payload)
	if err != nil {
		return result, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, serverURL+"/api/v1/client/heartbeat", bytes.NewReader(body))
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
		message, _ := io.ReadAll(io.LimitReader(response.Body, 8192))
		return result, fmt.Errorf("Server HTTP %s：%s", response.Status, strings.TrimSpace(string(message)))
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&result); err != nil && err != io.EOF {
		return result, fmt.Errorf("解析心跳响应: %w", err)
	}
	return result, nil
}
