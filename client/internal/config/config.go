// Package config reads the client-side resource configuration file.
package config

import (
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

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
	ServerURL    string     `json:"serverUrl"`
	ClientID     string     `json:"clientId"`
	HostID       string     `json:"hostId"`
	Token        string     `json:"token"`
	Listen       string     `json:"listen"`
	AdvertiseURL string     `json:"advertiseUrl"`
	NvidiaSMI    string     `json:"nvidiaSmi"`
	Interval     string     `json:"interval"`
	Resources    []Resource `json:"resources"`
}

// Resource mirrors the configuration entry before defaults and validation.
type Resource struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Provider  string   `json:"provider"`
	BaseURL   string   `json:"baseUrl"`
	Pipelines []string `json:"pipelines"`
	Enabled   *bool    `json:"enabled"`
}

// Load reads and validates a configuration file. Unknown fields are rejected
// so a typo cannot silently change scheduling behaviour.
func Load(path string) (File, error) {
	file, err := os.Open(path)
	if err != nil {
		return File{}, err
	}
	defer file.Close()
	decoder := json.NewDecoder(io.LimitReader(file, maxConfigFileBytes))
	decoder.DisallowUnknownFields()
	var loaded File
	if err := decoder.Decode(&loaded); err != nil {
		return File{}, fmt.Errorf("解析客户端配置 %s: %w", path, err)
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return File{}, fmt.Errorf("客户端配置 %s 只能包含一个 JSON 对象", path)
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
			return nil, fmt.Errorf("资源 %s 的 baseUrl 无效：%w", id, err)
		}
		if len(item.Pipelines) > MaxPipelines {
			return nil, fmt.Errorf("资源 %s 的 pipelines 不能超过 %d 个", id, MaxPipelines)
		}
		pipelines := make([]string, 0, len(item.Pipelines))
		seenPipelines := make(map[string]bool, len(item.Pipelines))
		for _, pipeline := range item.Pipelines {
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
		enabled := true
		if item.Enabled != nil {
			enabled = *item.Enabled
		}
		result = append(result, resource.Resource{
			ID: id, Name: name, Provider: provider, BaseURL: baseURL, Pipelines: pipelines, Enabled: enabled,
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
