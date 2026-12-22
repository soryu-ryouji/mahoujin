// Package config loads client identity, network settings and local trust policy.
// Workload configuration only comes from the authenticated Server bootstrap.
package config

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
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

const maxConfigFileBytes = 1 << 20

type File struct {
	UpdatePublicKey string  `toml:"update_public_key"`
	LogLevel        string  `toml:"log_level"`
	LogFormat       string  `toml:"log_format"`
	ServerURL       string  `toml:"server_url"`
	ClientID        string  `toml:"client_id"`
	HostID          string  `toml:"host_id"`
	Token           string  `toml:"token"`
	Listen          string  `toml:"listen"`
	AdvertiseURL    string  `toml:"advertise_url"`
	NvidiaSMI       string  `toml:"nvidia_smi"`
	Interval        string  `toml:"interval"`
	Client          *Client `toml:"client"`
	dir             string
}

// There is deliberately no resources, pipeline_files, start_command, upstream
// address, provider or bundle selection here. Trust is not workload policy.
type Client struct {
	Root            string            `toml:"root"`
	ComfyUIDir      string            `toml:"comfyui_dir"`
	KeyEnv          string            `toml:"key_env"`
	ServerPublicKey string            `toml:"server_public_key"`
	TrustedKey      ed25519.PublicKey `toml:"-"`
	PluginPython    string            `toml:"plugin_python"`
	ShareCache      bool              `toml:"share_cache"`
	AcceptFrom      []string          `toml:"accept_from"`
}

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
	var f File
	meta, err := toml.NewDecoder(bytes.NewReader(data)).Decode(&f)
	if err != nil {
		return File{}, fmt.Errorf("解析客户端配置 %s: %w", path, err)
	}
	if meta.IsDefined("resources") {
		return File{}, errors.New("Client 不接受 [[resources]]，请在 Server 的 runtime_file 中配置资源和管线")
	}
	if keys := meta.Undecoded(); len(keys) > 0 {
		return File{}, fmt.Errorf("客户端配置 %s 包含未知字段：%s", path, keys[0])
	}
	f.dir = filepath.Dir(path)
	return f, nil
}

func (f File) Duration() (time.Duration, error) {
	if strings.TrimSpace(f.Interval) == "" {
		return 0, nil
	}
	v, err := time.ParseDuration(strings.TrimSpace(f.Interval))
	if err != nil || v < 2*time.Second || v > 10*time.Second {
		return 0, errors.New("interval 必须在 2s-10s 之间")
	}
	return v, nil
}

var pythonName = regexp.MustCompile(`(?i)^python(3(\.[0-9]+)?)?(\.exe)?$`)

func (f File) Policy() (*Client, error) {
	var a Client
	if f.Client != nil {
		a = *f.Client
	} else if os.Getenv("MAHOUJIN_SYNC_KEY") == "" {
		return nil, nil
	}
	if a.KeyEnv == "" {
		a.KeyEnv = "MAHOUJIN_SYNC_KEY"
	}
	resolve := func(p string) (string, error) {
		if !filepath.IsAbs(p) {
			p = filepath.Join(f.dir, p)
		}
		return filepath.Abs(p)
	}
	var err error
	if a.Root, err = resolve(a.Root); err != nil {
		return nil, err
	}
	if a.ComfyUIDir == "" {
		a.ComfyUIDir = filepath.Join(a.Root, "assets", "comfyui")
	} else if a.ComfyUIDir, err = resolve(a.ComfyUIDir); err != nil {
		return nil, err
	}
	if env := strings.TrimSpace(os.Getenv("MAHOUJIN_SERVER_PUBLIC_KEY")); env != "" {
		a.ServerPublicKey = env
	}
	if a.ServerPublicKey != "" {
		key, err := base64.StdEncoding.DecodeString(a.ServerPublicKey)
		if err != nil || len(key) != ed25519.PublicKeySize {
			return nil, errors.New("server_public_key 必须是 Base64 编码的 Ed25519 公钥")
		}
		a.TrustedKey = key
	}
	if a.PluginPython != "" {
		if !pythonName.MatchString(filepath.Base(a.PluginPython)) {
			return nil, errors.New("client.plugin_python 必须是本机 Python 解释器路径")
		}
		if a.PluginPython, err = resolve(a.PluginPython); err != nil {
			return nil, err
		}
	}
	if len(a.AcceptFrom) > 64 {
		return nil, errors.New("client.accept_from 不能超过 64 个缓存节点")
	}
	for i, id := range a.AcceptFrom {
		if !bundle.Name.MatchString(id) || slices.Contains(a.AcceptFrom[:i], id) {
			return nil, errors.New("client.accept_from 无效")
		}
	}
	return &a, nil
}

func (a Client) Resource(b bundle.Bootstrap, client, nonce string) (resource.Resource, error) {
	p := b.Profile
	if !b.Verify([]byte(os.Getenv(a.KeyEnv)), client, nonce, a.TrustedKey) {
		return resource.Resource{}, errors.New("Server 资源配置或签名无效，请核对同步密钥和目录公钥")
	}
	s := &resource.Sync{Bootstrap: &b, Root: a.ComfyUIDir, KeyEnv: a.KeyEnv, ShareCache: a.ShareCache, AcceptFrom: a.AcceptFrom}
	if len(a.TrustedKey) > 0 {
		s.TrustedCode = true
		s.RuntimeSHA256, s.PluginPins = p.RuntimeSHA256, p.PluginPins
		s.PluginPython = a.PluginPython
	}
	port := strconv.Itoa(p.Port)
	r := resource.Resource{ID: p.ID, Name: p.Name, Provider: p.Provider, BaseURL: "http://127.0.0.1:" + port, Enabled: true, Capacity: 1, AllowFileUpload: &p.AllowUpload, Sync: s}
	for _, k := range p.Kinds {
		r.Kinds = append(r.Kinds, model.PipelineKind(k))
	}
	if s.RuntimeSHA256 != "" {
		base := strings.TrimSuffix(p.Portable, filepath.Ext(p.Portable))
		dir := filepath.Join(a.ComfyUIDir, filepath.FromSlash(base), "ComfyUI_windows_portable")
		python := filepath.Join(dir, "python_embeded", "python.exe")
		r.Start = &resource.Start{Dir: dir, Command: []string{python, "-u", "-s", filepath.Join("ComfyUI", "main.py"), "--base-directory", a.ComfyUIDir, "--windows-standalone-build", "--disable-auto-launch", "--listen", "127.0.0.1", "--port", port}}
	}
	return r, nil
}

func NormalizeURL(value string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(value))
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("需要不含凭据、查询参数或片段的 HTTP(S) 地址")
	}
	return strings.TrimRight(u.String(), "/"), nil
}
