package comfyui

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"mahoujin/client/provider/workflow"
	"mahoujin/contracts/model"
	"mahoujin/contracts/provider"
)

// ErrWorkflowExists is returned when overwrite is false and the target file
// already exists in ComfyUI's workflows directory.
var ErrWorkflowExists = provider.ErrWorkflowExists

func (c *Client) ValidateWorkflow(data []byte) error { return workflow.ValidateAPI(data) }

// SaveWorkflow writes an API-format workflow into ComfyUI's user workflow
// directory. The slash in "workflows/<name>" must stay URL-encoded for
// ComfyUI's /api/userdata route.
func (c *Client) SaveWorkflow(ctx context.Context, node model.Node, fileName string, body []byte, overwrite bool) error {
	fileName = strings.TrimSpace(fileName)
	if fileName == "" || strings.ContainsAny(fileName, `/\`) || strings.Contains(fileName, "..") {
		return fmt.Errorf("无效的 workflow 文件名: %q", fileName)
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	route := "/api/userdata/" + url.PathEscape("workflows/"+fileName)
	if overwrite {
		route += "?overwrite=true"
	} else {
		route += "?overwrite=false"
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint(node, route), bytes.NewReader(body))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := c.httpClient().Do(request)
	if err != nil {
		return err
	}
	if response.StatusCode == http.StatusConflict {
		response.Body.Close()
		return ErrWorkflowExists
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return responseError(response)
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, response.Body)
	return nil
}
