package worker

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"os"
	"slices"
	"strings"

	"mahoujin/client/internal/resource"
	"mahoujin/client/provider/comfyui"
	"mahoujin/client/provider/httpjob"
	"mahoujin/contracts/model"
	"mahoujin/contracts/provider"
)

type Resource = resource.Resource

// Resolve secrets only here. No transport or scheduler config is used to
// decide which provider, account or upstream a request can reach.
func bind(client, host string, r Resource) (*binding, error) {
	u, err := url.Parse(r.BaseURL)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, fmt.Errorf("无效的 base_url")
	}
	if (r.Provider == string(httpjob.ID) || r.ComfyKeyEnv != "") && u.Scheme != "https" && u.Hostname() != "localhost" && !net.ParseIP(u.Hostname()).IsLoopback() {
		return nil, fmt.Errorf("外部服务须使用 HTTPS，回环地址可用 HTTP")
	}
	if r.Capacity == 0 {
		r.Capacity = 1
	}
	if r.Capacity < 1 || r.Capacity > 128 {
		return nil, fmt.Errorf("capacity 必须在 1-128 之间")
	}
	n := model.Node{ID: r.ID, Provider: model.Provider(r.Provider), BaseURL: strings.TrimRight(r.BaseURL, "/"), HostID: host}
	explicit := len(r.Definitions) > 0
	var def provider.Definition
	var secret string
	switch n.Provider {
	case model.ProviderComfyUI:
		if r.TokenEnv != "" || r.Capacity != 1 {
			return nil, fmt.Errorf("ComfyUI 按主机独占，不接受 token_env 或多槽位")
		}
		c := comfyui.NewClient()
		if r.ComfyKeyEnv != "" {
			if r.AutoPipelines || !explicit {
				return nil, fmt.Errorf("comfy_api_key_env 必须指定 pipeline_files 并关闭自动发现")
			}
			secret, err = credential(r.ComfyKeyEnv, r.Enabled)
			c.PartnerKey = secret
		}
		def = comfyui.Definition(c)
	case httpjob.ID:
		if r.ComfyKeyEnv != "" || r.AutoPipelines || (r.Enabled && !explicit) {
			return nil, fmt.Errorf("HTTP Job 需要声明 pipeline_files，不支持自动发现及 comfy_api_key_env")
		}
		n.HostID = ""
		secret, err = credential(r.TokenEnv, r.Enabled)
		def = httpjob.Definition(n.BaseURL, secret)
	default:
		return nil, fmt.Errorf("未安装驱动 %q", r.Provider)
	}
	if err != nil {
		return nil, err
	}
	d := def.Descriptor
	if r.Kinds != nil {
		if len(r.Kinds) == 0 {
			return nil, fmt.Errorf("kinds 不可为空")
		}
		for i, k := range r.Kinds {
			if !slices.Contains(d.Kinds, k) || slices.Contains(r.Kinds[:i], k) {
				return nil, fmt.Errorf("不支持或重复的 kind %q", k)
			}
		}
		d.Kinds = slices.Clone(r.Kinds)
	}
	_, canDiscover := def.Driver.(provider.Discoverer)
	_, canUpload := def.Driver.(provider.FileUploader)
	if r.AutoPipelines && !canDiscover || r.AllowFileUpload != nil && *r.AllowFileUpload && !canUpload {
		return nil, fmt.Errorf("驱动不支持请求的操作")
	}
	d.Discovery = r.AutoPipelines
	d.FileUpload = canUpload && (r.AllowFileUpload == nil || *r.AllowFileUpload)
	public := model.ClientResource{ID: r.ID, Name: r.Name, Provider: n.Provider, AutoPipelines: r.AutoPipelines, Enabled: r.Enabled, Capacity: r.Capacity, Capability: d}
	var published []string
	for _, p := range r.Definitions {
		if p.Provider != n.Provider || slices.Contains(published, p.Name) || !slices.Contains(d.Kinds, p.Kind) {
			return nil, fmt.Errorf("管线 %s 重复或后端、类型不匹配", p.Name)
		}
		if err := def.ValidateConfig(p.Config); err != nil {
			return nil, fmt.Errorf("管线 %s: %w", p.Name, err)
		}
		if def.Schema != nil {
			required := def.Schema(p.Config)
			if p.InputSchema == nil {
				p.InputSchema = required
			} else if required != nil {
				for _, key := range required.Required {
					if !slices.Contains(p.InputSchema.Required, key) {
						p.InputSchema.Required = append(p.InputSchema.Required, key)
					}
				}
			}
		}
		pub, err := p.Publication()
		if err != nil {
			return nil, fmt.Errorf("管线 %s: %w", p.Name, err)
		}
		public.Publications = append(public.Publications, pub)
		published = append(published, pub.Name)
	}
	// Stable across restarts and credential rotation. A different target or
	// policy must never inherit a running job from a previous binding.
	identity, _ := json.Marshal([]any{client, host, r.ID, n.BaseURL, d, published, r.TokenEnv, r.ComfyKeyEnv})
	public.Binding = fmt.Sprintf("%x", sha256.Sum256(identity))
	return &binding{public: public, local: n, driver: def, secret: secret}, nil
}

func credential(name string, enabled bool) (string, error) {
	if name == "" || !enabled {
		return "", nil
	}
	key := strings.TrimSpace(os.Getenv(name))
	if key == "" || strings.ContainsAny(key, "\r\n") {
		return "", fmt.Errorf("未设置密钥环境变量或密钥无效")
	}
	return key, nil
}
