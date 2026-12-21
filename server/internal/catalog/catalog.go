// Package catalog materializes the operator's local TOML into immutable,
// signed manifests. Remote URLs and credentials are never sent to Clients.
package catalog

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/hmac"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/BurntSushi/toml"
	"mahoujin/contracts/bundle"
	"mahoujin/contracts/model"
)

type source struct {
	URL      string `toml:"url"`
	Path     string `toml:"path"`
	SHA256   string `toml:"sha256"`
	TokenEnv string `toml:"token_env"`
}
type pack struct {
	Name          string   `toml:"name"`
	Version       string   `toml:"version"`
	DependsOn     []string `toml:"depends_on"`
	Pipelines     []string `toml:"pipeline_files"`
	RequiredNodes []string `toml:"required_nodes"`
	Files         []source `toml:"files"`
}
type config struct {
	SigningKeyFile string         `toml:"signing_key_file"`
	Resource       bundle.Profile `toml:"resource"`
	KeyEnv         string         `toml:"key_env"`
	Bundles        []pack         `toml:"bundles"`
}
type State struct {
	SignsCode            bool              `json:"signsCode"`
	Profile              *bundle.Profile   `json:"profile,omitempty"`
	Offers               []bundle.Manifest `json:"offers"`
	Pending              []string          `json:"pending,omitempty"`
	PipelineDescriptions map[string]string `json:"pipelineDescriptions,omitempty"`
}

type pipeline struct {
	body       []byte
	definition *model.PipelineInput
}

type Catalog struct {
	signingKey ed25519.PrivateKey
	dir        string
	key        []byte
	cfg        config
	pipelines  map[string]pipeline
	templates  []bundle.Manifest
	http       *http.Client
	mu         sync.RWMutex
	ready      map[string]bundle.Manifest
	pending    map[string]string
}

func Load(file, data string, credentials ...string) (*Catalog, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, (2<<20)+1))
	if err != nil || len(raw) > 2<<20 {
		return nil, errors.New("无法读取资源目录或超过 2 MiB")
	}
	cfg := config{Resource: bundle.DefaultProfile()}
	meta, err := toml.Decode(string(raw), &cfg)
	if err != nil {
		return nil, fmt.Errorf("资源目录 TOML 无效: %w", err)
	}
	if keys := meta.Undecoded(); len(keys) > 0 {
		return nil, fmt.Errorf("资源目录未知字段 %s", keys[0])
	}
	if !cfg.Resource.Valid() {
		return nil, errors.New("resource 需要有效的回环 ComfyUI 端口、类型和便携包相对路径")
	}
	key := os.Getenv(cfg.KeyEnv)
	if len(strings.TrimSpace(key)) < 32 || slices.Contains(credentials, strings.TrimSpace(key)) {
		return nil, errors.New("资源目录 key_env 必须指定独立的至少 32 字节同步密钥")
	}
	if len(cfg.Bundles) < 1 || len(cfg.Bundles) > 32 {
		return nil, errors.New("资源目录需要 1–32 个资源包")
	}
	cfg.Bundles, err = dependencyOrder(cfg.Bundles)
	if err != nil {
		return nil, err
	}
	c := &Catalog{
		dir: filepath.Join(data, "catalog", "sha256"), cfg: cfg, key: []byte(key), http: downloadClient(),
		pipelines: map[string]pipeline{}, ready: map[string]bundle.Manifest{}, pending: map[string]string{},
	}
	if cfg.SigningKeyFile != "" {
		path := cfg.SigningKeyFile
		if !filepath.IsAbs(path) {
			path = filepath.Join(filepath.Dir(file), path)
		}
		keyFile, err := os.Open(path)
		if err != nil {
			return nil, fmt.Errorf("打开 signing_key_file: %w", err)
		}
		seed, err := io.ReadAll(io.LimitReader(keyFile, ed25519.SeedSize+1))
		keyFile.Close()
		if err != nil || len(seed) != ed25519.SeedSize || bytes.Equal(seed, c.key) {
			return nil, errors.New("signing_key_file 需要独立的 Ed25519 私钥种子文件")
		}
		c.signingKey = ed25519.NewKeyFromSeed(seed)
	}
	provisional := map[string]bundle.Manifest{}
	pipelineNames := map[string]string{}
	profile := &c.cfg.Resource
	profile.PluginPins = bundle.PluginPins{}
	for _, b := range cfg.Bundles {
		// Validate the complete layout before starting any downloads. File
		// sizes are placeholders until the content has passed SHA-256.
		m := bundle.Manifest{Name: b.Name, Version: b.Version, Pipelines: []bundle.File{}, RequiredNodes: b.RequiredNodes}
		m.DependsOn, _ = b.dependencyIDs(provisional)
		for _, p := range b.Pipelines {
			if !filepath.IsLocal(p) {
				return nil, fmt.Errorf("%s: 管线须在目录配置文件所在目录之下", b.Name)
			}
			buf, err := readPipeline(filepath.Join(filepath.Dir(file), p))
			if err != nil {
				return nil, fmt.Errorf("%s 管线 %s: %w", b.Name, p, err)
			}
			var d model.PipelineInput
			dec := json.NewDecoder(bytes.NewReader(buf))
			dec.DisallowUnknownFields()
			if dec.Decode(&d) != nil || dec.Decode(&struct{}{}) != io.EOF || d.Provider != model.ProviderComfyUI {
				return nil, fmt.Errorf("%s: 需要 ComfyUI 管线 JSON", p)
			}
			if !slices.Contains(cfg.Resource.Kinds, string(d.Kind)) {
				return nil, fmt.Errorf("%s: 管线类型不在 resource.kinds 中", p)
			}
			if err := d.PrepareWorkflow(); err != nil {
				return nil, fmt.Errorf("%s: %w", p, err)
			}
			pub, err := d.Publication()
			if err != nil {
				return nil, fmt.Errorf("%s: %w", p, err)
			}
			if other := pipelineNames[d.Name]; other != "" && other != pub.Digest {
				return nil, fmt.Errorf("中心目录中的同名管线 %s 定义不同", d.Name)
			}
			pipelineNames[d.Name] = pub.Digest
			body, _ := json.Marshal(pub.Definition)
			c.pipelines[pub.Digest] = pipeline{body: body, definition: pub.Definition}
			m.Pipelines = append(m.Pipelines, bundle.File{Path: d.Name, SHA256: pub.Digest, Size: int64(len(body))})
		}
		for _, s := range b.Files {
			if s.TokenEnv != "" {
				token := strings.TrimSpace(os.Getenv(s.TokenEnv))
				if s.TokenEnv == cfg.KeyEnv || token != "" && (token == strings.TrimSpace(key) || slices.Contains(credentials, token)) {
					return nil, fmt.Errorf("%s: 不得将内部凭据作为上游 token", b.Name)
				}
			}
			if _, err := s.downloadURL(); err != nil {
				return nil, fmt.Errorf("%s (%s): %w", b.Name, s.Path, err)
			}
			if bundle.RuntimePath(s.Path) {
				if s.Path != profile.Portable || profile.RuntimeSHA256 != "" && profile.RuntimeSHA256 != s.SHA256 {
					return nil, fmt.Errorf("%s: 运行时必须与 resource.portable 一致且版本唯一", b.Name)
				}
				profile.RuntimeSHA256 = s.SHA256
			}
			if bundle.PluginName(s.Path) != "" {
				if old := profile.PluginPins[s.Path]; old != "" && old != s.SHA256 {
					return nil, fmt.Errorf("%s: 插件文件版本冲突 %s", b.Name, s.Path)
				}
				profile.PluginPins[s.Path] = s.SHA256
			}
			m.Files = append(m.Files, bundle.File{Path: s.Path, SHA256: s.SHA256, Size: 1})
		}
		c.sign(&m)
		if !m.Valid() {
			return nil, fmt.Errorf("资源包 %q 名称、版本、安装路径、SHA-256 或插件声明无效（插件须指定 required_nodes）", b.Name)
		}
		provisional[b.Name] = m
		c.templates = append(c.templates, m)
		c.pending[b.Name] = "等待缓存"
	}
	if !profile.Valid() {
		return nil, errors.New("无效的运行时或插件清单")
	}
	for _, m := range c.templates {
		if !profile.PluginPins.Allows(m) {
			return nil, fmt.Errorf("资源包 %s 缺少同一插件的完整依赖", m.Name)
		}
	}
	if err = os.MkdirAll(c.dir, 0700); err != nil {
		return nil, err
	}
	return c, nil
}

func readPipeline(p string) ([]byte, error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, (8<<20)+1))
	if len(data) > 8<<20 {
		return nil, errors.New("超过 8 MiB")
	}
	return data, err
}

func (c *Catalog) sign(m *bundle.Manifest) {
	m.Revision = m.ID()
	m.Signature = bundle.MAC(c.key, "manifest-v1", bundle.Server, m.Revision)
}

func (c *Catalog) report(name, msg string) {
	c.mu.Lock()
	c.pending[name] = msg
	c.mu.Unlock()
}

// One sequential producer bounds network and disk load; only verified files
// are published. A broken upstream must not prevent other packs from loading.
func (c *Catalog) Run(ctx context.Context, log *slog.Logger) {
	verified := map[string]int64{}
	for {
		retry := false
		for i, b := range c.cfg.Bundles {
			if ctx.Err() != nil {
				return
			}
			c.mu.RLock()
			_, done := c.ready[b.Name]
			deps, missing := b.dependencyIDs(c.ready)
			c.mu.RUnlock()
			if done {
				continue
			}
			if missing != "" {
				c.report(b.Name, "等待依赖 "+missing)
				retry = true
				continue
			}
			m := c.templates[i]
			m.DependsOn = deps
			m.Files = slices.Clone(m.Files)
			var err error
			for j, s := range b.Files {
				n := verified[s.SHA256]
				if n == 0 {
					c.report(b.Name, "检查或下载 "+s.Path)
					n, err = c.cache(ctx, s)
					if err != nil {
						if ctx.Err() != nil {
							return
						}
						retry = true
						c.report(b.Name, s.Path+"："+err.Error()+"，稍后重试")
						log.Warn("资源缓存失败", "bundle", b.Name, "file", s.Path, "error", err)
						break
					}
					verified[s.SHA256] = n
				}
				m.Files[j].Size = n
			}
			if err != nil {
				continue
			}
			c.sign(&m)
			c.mu.Lock()
			c.ready[b.Name] = m
			delete(c.pending, b.Name)
			c.mu.Unlock()
			log.Info("Server 资源包已就绪", "bundle", b.Name, "version", b.Version)
		}
		if !retry {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Minute):
		}
	}
}

func (c *Catalog) Snapshot() State {
	out := State{Offers: []bundle.Manifest{}, PipelineDescriptions: map[string]string{}}
	if c == nil {
		return out
	}
	profile := c.Profile()
	out.Profile = &profile
	out.SignsCode = c.SignsCode()
	c.mu.RLock()
	defer c.mu.RUnlock()
	for _, b := range c.cfg.Bundles {
		if m, ok := c.ready[b.Name]; ok {
			out.Offers = append(out.Offers, m)
			// The picker needs the intended use, not the workflow or local paths.
			for _, p := range m.Pipelines {
				out.PipelineDescriptions[p.SHA256] = c.pipelines[p.SHA256].definition.Description
			}
		} else {
			out.Pending = append(out.Pending, b.Name+"："+c.pending[b.Name])
		}
	}
	return out
}

// A Client token alone is insufficient: require a live deployment grant
// for this exact target and digest. Serve only content from the ready set.
func (c *Catalog) Serve(w http.ResponseWriter, r *http.Request, d bundle.Deployment, ticket, digest string) {
	proof := bundle.MAC(c.key, "server-blob-v1", ticket, d.ID, d.Target, digest)
	if ticket == "" || !hmac.Equal([]byte(proof), []byte(r.Header.Get("X-Mahoujin-Proof"))) {
		http.NotFound(w, r)
		return
	}
	selected, err := c.Select(d.Bundles)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	for _, m := range selected {
		for _, f := range slices.Concat(m.Files, m.Pipelines) {
			if f.SHA256 != digest {
				continue
			}
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Content-Type", "application/octet-stream")
			if p, ok := c.pipelines[digest]; ok {
				http.ServeContent(w, r, digest, time.Time{}, bytes.NewReader(p.body))
				return
			}
			file, err := os.Open(filepath.Join(c.dir, digest))
			if err != nil {
				http.NotFound(w, r)
				return
			}
			defer file.Close()
			info, err := file.Stat()
			if err != nil || info.Size() != f.Size || !info.Mode().IsRegular() {
				http.Error(w, "cache changed", 409)
				return
			}
			http.ServeContent(w, r, digest, time.Time{}, file)
			return
		}
	}
	http.NotFound(w, r)
}
