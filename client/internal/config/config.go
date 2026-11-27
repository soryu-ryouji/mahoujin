// Package config reads the client-side resource configuration file.
package config

import (
	"bytes"
	"fmt"
	"io"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/BurntSushi/toml"

	"mahoujin/client/internal/resource"
)

const (
	MaxResources       = 32
	MaxPipelines       = 64
	MaxNameRunes       = 100
	maxConfigFileBytes = 1 << 20
)

var (
	namePattern     = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$`)
	providerPattern = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)
)

// File is the on-disk client configuration. Command-line flags override these
// values; environment variables override them except when a flag is given.
type File struct {
	ServerURL    string     `toml:"server_url"`
	ClientID     string     `toml:"client_id"`
	HostID       string     `toml:"host_id"`
	Token        string     `toml:"token"`
	Listen       string     `toml:"listen"`
	AdvertiseURL string     `toml:"advertise_url"`
	NvidiaSMI    string     `toml:"nvidia_smi"`
	Interval     string     `toml:"interval"`
	Resources    []Resource `toml:"resources"`
}

// Resource mirrors the configuration entry before defaults and validation.
// Pipelines is a pointer so an explicit `pipelines = []` can be distinguished
// from an omitted key.
type Resource struct {
	ID            string    `toml:"id"`
	Name          string    `toml:"name"`
	Provider      string    `toml:"provider"`
	BaseURL       string    `toml:"base_url"`
	Pipelines     *[]string `toml:"pipelines"`
	AutoPipelines *bool     `toml:"auto_pipelines"`
	Enabled       *bool     `toml:"enabled"`
}

// Load reads and validates a TOML configuration file. Unknown fields are
// rejected so a typo cannot silently change scheduling behaviour.
func Load(path string) (File, error) {
	file, err := os.Open(path)
	if err != nil {
		return File{}, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxConfigFileBytes+1))
	if err != nil {
		return File{}, err
	}
	if len(data) > maxConfigFileBytes {
		return File{}, fmt.Errorf("客户端配置 %s 超过 %d 字节", path, maxConfigFileBytes)
	}
	var loaded File
	metadata, err := toml.NewDecoder(bytes.NewReader(data)).Decode(&loaded)
	if err != nil {
		return File{}, fmt.Errorf("解析客户端配置 %s: %w", path, err)
	}
	if undecoded := metadata.Undecoded(); len(undecoded) > 0 {
		keys := make([]string, 0, len(undecoded))
		for _, key := range undecoded {
			keys = append(keys, key.String())
		}
		return File{}, fmt.Errorf("客户端配置 %s 包含未知字段：%s", path, strings.Join(keys, ", "))
	}
	return loaded, nil
}

// Duration parses and validates the optional interval string.
func (f File) Duration() (time.Duration, error) {
	if strings.TrimSpace(f.Interval) == "" {
		return 0, nil
	}
	value, err := time.ParseDuration(strings.TrimSpace(f.Interval))
	if err != nil {
		return 0, fmt.Errorf("interval 格式无效: %w", err)
	}
	if value < 2*time.Second || value > 10*time.Second {
		return 0, fmt.Errorf("interval 必须在 2s-10s 之间")
	}
	return value, nil
}

// NormalizeResources applies defaults and validates every declared resource.
func (f File) NormalizeResources() ([]resource.Resource, error) {
	if len(f.Resources) > MaxResources {
		return nil, fmt.Errorf("resources 不能超过 %d 个", MaxResources)
	}
	result := make([]resource.Resource, 0, len(f.Resources))
	seen := make(map[string]bool, len(f.Resources))
	for index, item := range f.Resources {
		id := strings.TrimSpace(item.ID)
		name := strings.TrimSpace(item.Name)
		provider := strings.ToLower(strings.TrimSpace(item.Provider))
		if !namePattern.MatchString(id) {
			return nil, fmt.Errorf("resources[%d].id %q 需为 1-64 位字母、数字、点、下划线或连字符", index, id)
		}
		if seen[id] {
			return nil, fmt.Errorf("资源 id %s 重复", id)
		}
		seen[id] = true
		if name == "" {
			name = id
		}
		if len([]rune(name)) > MaxNameRunes {
			return nil, fmt.Errorf("资源 %s 的 name 不能超过 %d 个字符", id, MaxNameRunes)
		}
		if !providerPattern.MatchString(provider) {
			return nil, fmt.Errorf("资源 %s 的 provider 无效：%q", id, item.Provider)
		}
		baseURL, err := normalizeURL(item.BaseURL)
		if err != nil {
			return nil, fmt.Errorf("资源 %s 的 base_url 无效：%w", id, err)
		}
		declared := []string{}
		if item.Pipelines != nil {
			declared = *item.Pipelines
		}
		if len(declared) > MaxPipelines {
			return nil, fmt.Errorf("资源 %s 的 pipelines 不能超过 %d 个", id, MaxPipelines)
		}
		pipelines := make([]string, 0, len(declared))
		seenPipelines := make(map[string]bool, len(declared))
		for _, pipeline := range declared {
			pipeline = strings.TrimSpace(pipeline)
			if !namePattern.MatchString(pipeline) {
				return nil, fmt.Errorf("资源 %s 的管线名称无效：%q", id, pipeline)
			}
			if seenPipelines[pipeline] {
				return nil, fmt.Errorf("资源 %s 重复声明管线 %s", id, pipeline)
			}
			seenPipelines[pipeline] = true
			pipelines = append(pipelines, pipeline)
		}
		// Omitting pipelines opts a ComfyUI resource into server-side
		// discovery. YuE2 has a single default pipeline, so an explicit empty
		// list means the same thing; only a non-empty list selects manual
		// mode. autoPipelines can force the decision either way.
		autoPipelines := false
		switch provider {
		case "comfyui":
			autoPipelines = item.Pipelines == nil
		case "yue2":
			autoPipelines = len(pipelines) == 0
		}
		if item.AutoPipelines != nil {
			autoPipelines = *item.AutoPipelines
		}
		enabled := true
		if item.Enabled != nil {
			enabled = *item.Enabled
		}
		result = append(result, resource.Resource{
			ID: id, Name: name, Provider: provider, BaseURL: baseURL, Pipelines: pipelines,
			AutoPipelines: autoPipelines, Enabled: enabled,
		})
	}
	return result, nil
}

func normalizeURL(value string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(value))
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.User != nil {
		return "", fmt.Errorf("必须是有效的 HTTP(S) 地址，且不能包含用户信息")
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", fmt.Errorf("不能包含查询参数或片段")
	}
	return strings.TrimRight(parsed.String(), "/"), nil
}

// NormalizeURL applies the shared HTTP(S) URL rules to the advertise URL.
func NormalizeURL(value string) (string, error) {
	return normalizeURL(value)
}
