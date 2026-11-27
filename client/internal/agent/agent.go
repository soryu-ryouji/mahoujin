// Package agent exposes the resources configured on this machine to the
// Mahoujin server. The server reaches each resource through an authenticated
// reverse proxy, so provider protocol knowledge stays in one place.
package agent

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"

	"mahoujin/client/internal/resource"
)

// PathPrefix is the agent route the server uses. It is part of the server-client
// contract and must stay in sync with the server's authorized transport.
const PathPrefix = "/agent/v1/resources/"

const maxRequestBody int64 = 32 << 20

type Agent struct {
	clientID  string
	hostID    string
	token     string
	ordered   []resource.Resource
	byID      map[string]resource.Resource
	targets   map[string]*url.URL
	transport http.RoundTripper
	handler   http.Handler
}

// New builds the agent handler. Resource base URLs must already be validated;
// this repeats the check so a programmatic caller cannot bypass it.
func New(clientID, hostID, token string, resources []resource.Resource) (*Agent, error) {
	if strings.TrimSpace(token) == "" {
		return nil, errors.New("agent token 不能为空")
	}
	agent := &Agent{
		clientID: clientID, hostID: hostID, token: token,
		byID: make(map[string]resource.Resource, len(resources)), targets: make(map[string]*url.URL, len(resources)),
		transport: defaultTransport(),
	}
	for _, item := range resources {
		target, err := url.Parse(item.BaseURL)
		if err != nil || target.Host == "" || (target.Scheme != "http" && target.Scheme != "https") {
			return nil, fmt.Errorf("资源 %s 的 baseUrl 无效: %q", item.ID, item.BaseURL)
		}
		if _, exists := agent.byID[item.ID]; exists {
			return nil, fmt.Errorf("资源 id %s 重复", item.ID)
		}
		agent.ordered = append(agent.ordered, item)
		agent.byID[item.ID] = item
		agent.targets[item.ID] = target
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/agent/v1/info", agent.handleInfo)
	mux.HandleFunc(PathPrefix+"{id}", agent.handleResource)
	mux.HandleFunc(PathPrefix+"{id}/{path...}", agent.handleResource)
	agent.handler = agent.authenticate(mux)
	return agent, nil
}

func defaultTransport() http.RoundTripper {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DialContext = (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	transport.ResponseHeaderTimeout = time.Minute
	transport.TLSHandshakeTimeout = 10 * time.Second
	transport.MaxIdleConnsPerHost = 8
	return transport
}

func (a *Agent) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	a.handler.ServeHTTP(writer, request)
}

func (a *Agent) authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		token := ""
		if authorization := request.Header.Get("Authorization"); strings.HasPrefix(authorization, "Bearer ") {
			token = strings.TrimSpace(strings.TrimPrefix(authorization, "Bearer "))
		}
		if subtle.ConstantTimeCompare([]byte(token), []byte(a.token)) != 1 {
			writeError(writer, http.StatusUnauthorized, "无效或缺失的 client token")
			return
		}
		next.ServeHTTP(writer, request)
	})
}

func (a *Agent) handleInfo(writer http.ResponseWriter, _ *http.Request) {
	writeJSON(writer, http.StatusOK, map[string]any{
		"clientId": a.clientID, "hostId": a.hostID, "resources": a.ordered,
	})
}

func (a *Agent) handleResource(writer http.ResponseWriter, request *http.Request) {
	id := request.PathValue("id")
	item, ok := a.byID[id]
	if !ok {
		writeError(writer, http.StatusNotFound, "资源不存在")
		return
	}
	if !item.Enabled {
		writeError(writer, http.StatusServiceUnavailable, "资源已在 client 配置中停用")
		return
	}
	target := a.targets[id]
	suffix := strings.TrimPrefix(request.URL.Path, PathPrefix+id)
	if !strings.HasPrefix(suffix, "/") {
		suffix = "/" + suffix
	}
	// Keep RawPath as well: ComfyUI's userdata route requires an encoded slash
	// (workflows%2Ffile.json) and returns 404 for the decoded form.
	escapedSuffix := strings.TrimPrefix(request.URL.EscapedPath(), PathPrefix+id)
	if !strings.HasPrefix(escapedSuffix, "/") {
		escapedSuffix = "/" + escapedSuffix
	}
	if request.Body != nil {
		request.Body = http.MaxBytesReader(writer, request.Body, maxRequestBody)
	}
	proxy := &httputil.ReverseProxy{
		Rewrite: func(out *httputil.ProxyRequest) {
			out.Out.URL.Scheme = target.Scheme
			out.Out.URL.Host = target.Host
			out.Out.URL.Path = joinURLPath(target.Path, suffix)
			out.Out.URL.RawPath = joinURLPath(target.EscapedPath(), escapedSuffix)
			if out.Out.URL.RawPath == out.Out.URL.Path {
				out.Out.URL.RawPath = ""
			}
			out.Out.URL.RawQuery = out.In.URL.RawQuery
			out.Out.Host = target.Host
			// The client token authenticates server-to-client traffic only; never
			// forward it to the generation service.
			out.Out.Header.Del("Authorization")
			out.Out.Header.Del("X-API-Key")
			out.Out.Header.Del("X-Api-Key")
		},
		Transport:     a.transport,
		FlushInterval: -1,
		ErrorHandler: func(writer http.ResponseWriter, _ *http.Request, err error) {
			writeError(writer, http.StatusBadGateway, "转发到资源失败: "+err.Error())
		},
	}
	proxy.ServeHTTP(writer, request)
}

func joinURLPath(base, suffix string) string {
	base = strings.TrimSuffix(base, "/")
	if suffix == "" {
		suffix = "/"
	}
	if !strings.HasPrefix(suffix, "/") {
		suffix = "/" + suffix
	}
	return base + suffix
}

func writeJSON(writer http.ResponseWriter, status int, value any) {
	writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	writer.WriteHeader(status)
	_ = json.NewEncoder(writer).Encode(value)
}

func writeError(writer http.ResponseWriter, status int, message string) {
	writeJSON(writer, status, map[string]any{"error": map[string]string{"code": http.StatusText(status), "message": message}})
}
