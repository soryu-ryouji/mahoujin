// Package config reads the client-side resource configuration file.
package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/BurntSushi/toml"

	"mahoujin/client/internal/resource"
	"mahoujin/contracts/bundle"
	"mahoujin/contracts/model"
)

const (
	MaxResources       = 32
	MaxPipelines       = 64
	MaxNameRunes       = 100
	maxConfigFileBytes = 1 << 20
)

var pythonName = regexp.MustCompile(`(?i)^python(3(\.[0-9]+)?)?(\.exe)?$`)
var providerPattern = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)
var namePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$`)

// File is the on-disk client configuration. Command-line flags override these
// values; environment variables override them except when a flag is given.
type File struct {
	UpdatePublicKey string `toml:"update_public_key"`
	dir             string
	LogLevel        string     `toml:"log_level"`
	LogFormat       string     `toml:"log_format"`
	ServerURL       string     `toml:"server_url"`
	ClientID        string     `toml:"client_id"`
	HostID          string     `toml:"host_id"`
	Token           string     `toml:"token"`
	Listen          string     `toml:"listen"`
	AdvertiseURL    string     `toml:"advertise_url"`
	NvidiaSMI       string     `toml:"nvidia_smi"`
	Interval        string     `toml:"interval"`
	Resources       []Resource `toml:"resources"`
}

// Resource mirrors the configuration entry before defaults and validation.
type Resource struct {
	Sync            *resource.Sync       `toml:"sync"`
	PipelineFiles   []string             `toml:"pipeline_files"`
	TokenEnv        string               `toml:"token_env"`
	Capacity        *int                 `toml:"capacity"`
	Kinds           []model.PipelineKind `toml:"kinds"`
	AllowFileUpload *bool                `toml:"allow_file_upload"`
	ComfyKeyEnv     string               `toml:"comfy_api_key_env"`
	ID              string               `toml:"id"`
	Name            string               `toml:"name"`
	Provider        string               `toml:"provider"`
	BaseURL         string               `toml:"base_url"`
	StartCommand    []string             `toml:"start_command"`
	StartDir        string               `toml:"start_dir"`

	AutoPipelines *bool `toml:"auto_pipelines"`
	Enabled       *bool `toml:"enabled"`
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
	loaded.dir = filepath.Dir(path)
	return loaded, nil
}

func readPipeline(path string) (model.PipelineInput, error) {
	var p model.PipelineInput
	file, err := os.Open(path)
	if err != nil {
		return p, err
	}
	defer file.Close()
	reader := &io.LimitedReader{R: file, N: (8 << 20) + 1}
	decoder := json.NewDecoder(reader)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&p); err != nil {
		return p, err
	}
	if decoder.Decode(&struct{}{}) != io.EOF || reader.N == 0 {
		return p, fmt.Errorf("需要单个不超过 8 MiB 的管线 JSON 对象")
	}
	return p, nil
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
	startPorts := map[int]string{}
	var syncEnabled bool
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
			return nil, fmt.Errorf("资源 %s 的 provider %q 格式无效", id, item.Provider)
		}
		baseURL, err := normalizeURL(item.BaseURL)
		if err != nil {
			return nil, fmt.Errorf("资源 %s 的 base_url 无效：%w", id, err)
		}
		if len(item.PipelineFiles) > MaxPipelines {
			return nil, fmt.Errorf("资源 %s 的 pipeline_files 不能超过 %d 个", id, MaxPipelines)
		}
		seenPipelines := map[string]bool{}
		var definitions []model.PipelineInput
		for _, path := range item.PipelineFiles {
			if !filepath.IsAbs(path) {
				path = filepath.Join(f.dir, path)
			}
			p, err := readPipeline(path)
			if err != nil {
				return nil, fmt.Errorf("资源 %s 的管线文件 %s: %w", id, path, err)
			}
			if !namePattern.MatchString(p.Name) || seenPipelines[p.Name] || string(p.Provider) != provider {
				return nil, fmt.Errorf("资源 %s 管线 %q 名称无效、重复或后端不匹配", id, p.Name)
			}
			seenPipelines[p.Name] = true
			definitions = append(definitions, p)
		}
		// An explicit empty list selects manual mode, unlike an omitted field.
		autoPipelines := item.PipelineFiles == nil && provider == "comfyui"
		if item.AutoPipelines != nil {
			autoPipelines = *item.AutoPipelines
		}
		enabled := true
		if item.Enabled != nil {
			enabled = *item.Enabled
		}
		var syncConfig *resource.Sync
		if item.Sync != nil {
			s := *item.Sync
			u, _ := url.Parse(baseURL)
			if syncEnabled || provider != "comfyui" || autoPipelines || item.ComfyKeyEnv != "" || (!net.ParseIP(u.Hostname()).IsLoopback() && u.Hostname() != "localhost") {
				return nil, fmt.Errorf("资源 %s：sync 仅支持一个回环 ComfyUI 资源，须关闭自动发现和付费密钥", id)
			}
			if strings.TrimSpace(s.Root) == "" || s.KeyEnv == "" || (!s.AcceptServer && len(s.AcceptFrom)+len(s.Bundles) == 0) || len(s.Bundles) > 32 || len(s.AcceptFrom) > 64 {
				return nil, fmt.Errorf("资源 %s：sync 需要 root、key_env 和 accept_server、bundles 或 accept_from", id)
			}
			if s.RuntimeSHA256 != "" && (!s.AcceptServer || !bundle.Digest.MatchString(s.RuntimeSHA256)) || s.ShareCache && !s.AcceptServer {
				return nil, fmt.Errorf("资源 %s：运行时需固定 SHA-256，运行时与缓存共享均须启用 accept_server", id)
			}
			if !s.PluginPins.Valid() || (len(s.PluginPins) > 0 && !s.AcceptServer) {
				return nil, fmt.Errorf("资源 %s：插件需要 accept_server 和完整的 plugin_pins 文件名及 SHA-256", id)
			}
			if s.PluginPython != "" {
				if !filepath.IsAbs(s.PluginPython) {
					s.PluginPython = filepath.Join(f.dir, s.PluginPython)
				}
				s.PluginPython, err = filepath.Abs(s.PluginPython)
				if err != nil {
					return nil, err
				}
				if !pythonName.MatchString(filepath.Base(s.PluginPython)) {
					return nil, fmt.Errorf("资源 %s：plugin_python 必须指向本机 Python 解释器", id)
				}
			}
			for path := range s.PluginPins {
				if strings.HasSuffix(path, ".whl") && s.PluginPython == "" {
					return nil, fmt.Errorf("资源 %s：离线安装 wheel 需要 plugin_python", id)
				}
			}
			if !filepath.IsAbs(s.Root) {
				s.Root = filepath.Join(f.dir, s.Root)
			}
			s.Root, err = filepath.Abs(s.Root)
			if err != nil {
				return nil, err
			}
			for _, peer := range s.AcceptFrom {
				if !namePattern.MatchString(peer) {
					return nil, fmt.Errorf("资源 %s：accept_from 无效", id)
				}
			}
			packs := map[string]bool{}
			for _, b := range s.Bundles {
				if !namePattern.MatchString(b.Name) || !namePattern.MatchString(b.Version) || packs[b.Name] || len(b.Pipelines) == 0 || len(b.Pipelines) > MaxPipelines || len(b.Files) > 256 {
					return nil, fmt.Errorf("资源 %s：资源包名称、版本或数量无效", id)
				}
				packs[b.Name] = true
				for j, n := range b.Pipelines {
					if slices.Contains(b.Pipelines[:j], n) {
						return nil, fmt.Errorf("资源包 %s：重复的管线 %s", b.Name, n)
					}
					if !seenPipelines[n] {
						return nil, fmt.Errorf("资源包 %s：管线 %s 未列入 pipeline_files", b.Name, n)
					}
				}
				for j, p := range b.Files {
					if slices.ContainsFunc(b.Files[:j], func(other string) bool { return strings.EqualFold(p, other) }) {
						return nil, fmt.Errorf("资源包 %s：重复的文件", b.Name)
					}
					if !bundle.ValidPath(p) {
						return nil, fmt.Errorf("资源包 %s：文件路径不在共享范围内", b.Name)
					}
				}
			}
			if enabled {
				syncEnabled = true
				syncConfig = &s
			}
		}
		start, port, err := item.normalizeStart(f.dir, baseURL)
		if err != nil {
			return nil, fmt.Errorf("资源 %s：%w", id, err)
		}
		if start != nil && enabled {
			if other := startPorts[port]; other != "" {
				return nil, fmt.Errorf("资源 %s 和 %s 不能同时为本机端口 %d 配置 start_command", id, other, port)
			}
			startPorts[port] = id
		}
		capacity := 1
		if item.Capacity != nil {
			capacity = *item.Capacity
		}
		if capacity < 1 || capacity > 128 || (item.Kinds != nil && len(item.Kinds) == 0) {
			return nil, fmt.Errorf("资源 %s 需要 1-128 的 capacity，kinds 不可为空", id)
		}
		result = append(result, resource.Resource{
			TokenEnv: strings.TrimSpace(item.TokenEnv), Capacity: capacity, Kinds: item.Kinds, AllowFileUpload: item.AllowFileUpload,
			ComfyKeyEnv: strings.TrimSpace(item.ComfyKeyEnv), ID: id, Name: name, Provider: provider, BaseURL: baseURL,
			AutoPipelines: autoPipelines, Enabled: enabled, Definitions: definitions, Start: start, Sync: syncConfig,
		})
	}
	return result, nil
}

func (r Resource) normalizeStart(configDir, baseURL string) (*resource.Start, int, error) {
	if r.StartCommand == nil && r.StartDir == "" {
		return nil, 0, nil
	}
	if len(r.StartCommand) == 0 || strings.TrimSpace(r.StartCommand[0]) == "" {
		return nil, 0, fmt.Errorf("start_command 需要非空的程序名和可选的参数列表")
	}
	if strings.ContainsRune(r.StartDir, 0) || slices.ContainsFunc(r.StartCommand, func(s string) bool { return strings.ContainsRune(s, 0) }) {
		return nil, 0, fmt.Errorf("start_command 和 start_dir 不能包含空字符")
	}
	u, _ := url.Parse(baseURL) // Already validated by normalizeURL.
	if !strings.EqualFold(u.Hostname(), "localhost") && !net.ParseIP(u.Hostname()).IsLoopback() {
		return nil, 0, fmt.Errorf("start_command 仅限 base_url 为本机回环地址的资源")
	}
	port := 80
	if u.Scheme == "https" {
		port = 443
	}
	if u.Port() != "" {
		port, _ = strconv.Atoi(u.Port())
		if port < 1 || port > 65535 {
			return nil, 0, fmt.Errorf("base_url 端口无效")
		}
	}
	dir := r.StartDir
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(configDir, dir)
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, 0, fmt.Errorf("start_dir 无效：%w", err)
	}
	// exec.Command resolves bare names via PATH, but relative paths must
	// resolve against the program's working directory on every platform.
	argv := slices.Clone(r.StartCommand)
	if !filepath.IsAbs(argv[0]) && filepath.Base(argv[0]) != argv[0] {
		argv[0] = filepath.Join(dir, argv[0])
	}
	return &resource.Start{Command: argv, Dir: dir}, port, nil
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
