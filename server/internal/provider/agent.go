package provider

import (
	"net/http"
	"strings"
)

// AgentPathPrefix is the client agent route. Node base URLs point here, so the
// server authenticates those requests with the shared client token while
// leaving direct (test or legacy) endpoints untouched.
const AgentPathPrefix = "/agent/v1/resources/"

type agentAuthTransport struct {
	base  http.RoundTripper
	token string
}

func (t agentAuthTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	if t.token == "" || !strings.HasPrefix(request.URL.Path, AgentPathPrefix) || request.Header.Get("Authorization") != "" {
		return t.base.RoundTrip(request)
	}
	clone := request.Clone(request.Context())
	clone.Header.Set("Authorization", "Bearer "+t.token)
	return t.base.RoundTrip(clone)
}

// NewAgentHTTPClient returns the HTTP client providers must use for client-owned
// resources. It never sends the client token anywhere except agent paths.
func NewAgentHTTPClient(clientToken string) *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	return &http.Client{Transport: agentAuthTransport{base: transport, token: clientToken}}
}
