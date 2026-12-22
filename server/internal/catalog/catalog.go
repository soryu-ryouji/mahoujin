// Package catalog materializes the operator's local TOML into immutable,
// content-addressed manifests. Remote URLs and credentials never reach Clients.
package catalog

import (
	"bytes"
	"context"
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

// pipelinePack declares one pipeline bundle: a single pipeline JSON plus the
// bundles it depends on.
type pipelinePack struct {
	Name      string   `toml:"name"`
	Version   string   `toml:"version"`
	File      string   `toml:"file"`
	DependsOn []string `toml:"depends_on"`
}

// entryPack only composes other bundles. It contributes no files or pipelines.
type entryPack struct {
	Name      string   `toml:"name"`
	Version   string   `toml:"version"`
	DependsOn []string `toml:"depends_on"`
}

// assetPack is a downloadable resource group: runtime archive, plugin, or models.
type assetPack struct {
	Name          string   `toml:"name"`
	Version       string   `toml:"version"`
	DependsOn     []string `toml:"depends_on"`
	RequiredNodes []string `toml:"required_nodes"`
	Files         []source `toml:"files"`
}

// pack is the internal, compiled form shared by all three authoring groups.
// Pipelines and files are still content of one bundle manifest.
type pack struct {
	Name          string
	Version       string
	DependsOn     []string
	Pipelines     []string
	RequiredNodes []string
	Files         []source
}

type runtimeFile struct {
	Runtime struct {
		ComfyUI comfyUIConfig `toml:"comfyui"`
	} `toml:"runtime"`
}

type comfyUIConfig struct {
	bundle.Profile
	Pipelines []pipelinePack `toml:"pipelines"`
	Entries   []entryPack    `toml:"entries"`
	Assets    []assetPack    `toml:"assets"`
	bundles   []pack
}

// flatten compiles the three authoring sections into one bundle list. Each
// section has a single role; unknown fields are rejected by the TOML decoder
// and missing role content is rejected here before dependency resolution.
func (c *comfyUIConfig) flatten() error {
	packs := make([]pack, 0, len(c.Pipelines)+len(c.Entries)+len(c.Assets))
	for _, p := range c.Pipelines {
		if p.File == "" {
			return fmt.Errorf("管线 %q 需要 file", p.Name)
		}
		packs = append(packs, pack{Name: p.Name, Version: p.Version, Pipelines: []string{p.File}, DependsOn: p.DependsOn})
	}
	for _, e := range c.Entries {
		if len(e.DependsOn) == 0 {
			return fmt.Errorf("安装入口 %q 至少需要一个 depends_on", e.Name)
		}
		packs = append(packs, pack{Name: e.Name, Version: e.Version, DependsOn: e.DependsOn})
	}
	for _, a := range c.Assets {
		if len(a.Files) == 0 {
			return fmt.Errorf("资源 %q 至少需要一个 [[runtime.comfyui.assets.files]]", a.Name)
		}
		packs = append(packs, pack{Name: a.Name, Version: a.Version, DependsOn: a.DependsOn, RequiredNodes: a.RequiredNodes, Files: a.Files})
	}
	c.bundles = packs
	return nil
}

type State struct {
	Profile              *bundle.Profile   `json:"profile,omitempty"`
	Offers               []bundle.Manifest `json:"offers"`
	Uncached             []bundle.Manifest `json:"uncached,omitempty"`
	Pending              []string          `json:"pending,omitempty"`
	PipelineDescriptions map[string]string `json:"pipelineDescriptions,omitempty"`
	PipelineAliases      map[string]string `json:"pipelineAliases,omitempty"`
}

type pipeline struct {
	body       []byte
	definition *model.PipelineInput
}

type Catalog struct {
	dir        string
	paths      map[string][]string // SHA-256 -> declared paths, fixed at load time
	cfg        comfyUIConfig
	pipelines  map[string]pipeline
	templates  []bundle.Manifest
	http       *http.Client
	mu         sync.RWMutex
	verified   map[string]os.FileInfo // manifest path -> last verified file
	mismatched map[string]os.FileInfo // failed SHA-256 checks, never served
	ready      map[string]bundle.Manifest
	pending    map[string]string
	wanted     map[string]map[string]bool // package -> owners waiting on it
	wake       chan struct{}
	fetching   string
	cancel     context.CancelFunc
}

// Open validates the catalog without creating directories or starting downloads.
func Open(file string, credentials ...string) (*Catalog, error) {
	return load(file, true, credentials...)
}

// Load prepares an eager one-shot catalog for offline preloading.
func Load(file string, credentials ...string) (*Catalog, error) {
	return load(file, false, credentials...)
}

func load(file string, onDemand bool, credentials ...string) (*Catalog, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, (2<<20)+1))
	if err != nil || len(raw) > 2<<20 {
		return nil, errors.New("无法读取资源目录或超过 2 MiB")
	}
	var document runtimeFile
	document.Runtime.ComfyUI.Profile = bundle.DefaultProfile()
	meta, err := toml.Decode(string(raw), &document)
	if err != nil {
		return nil, fmt.Errorf("资源目录 TOML 无效: %w", err)
	}
	if keys := meta.Undecoded(); len(keys) > 0 {
		return nil, fmt.Errorf("资源目录未知字段 %s", keys[0])
	}
	cfg := document.Runtime.ComfyUI
	assetDir := filepath.Join(filepath.Dir(file), "assets", "comfyui")
	if !cfg.Profile.Valid() {
		return nil, errors.New("[runtime.comfyui] 需要有效的回环 ComfyUI 端口、类型和便携包相对路径")
	}
	if err := cfg.flatten(); err != nil {
		return nil, err
	}
	if len(cfg.bundles) < 1 || len(cfg.bundles) > 32 {
		return nil, errors.New("资源目录需要 1–32 个资源包")
	}
	cfg.bundles, err = dependencyOrder(cfg.bundles)
	if err != nil {
		return nil, err
	}
	c := &Catalog{
		dir: assetDir, cfg: cfg, http: downloadClient(),
		pipelines: map[string]pipeline{}, ready: map[string]bundle.Manifest{}, pending: map[string]string{},
	}
	provisional := map[string]bundle.Manifest{}
	pipelineNames := map[string]string{}
	profile := &c.cfg.Profile
	profile.PluginPins = bundle.PluginPins{}
	for _, b := range cfg.bundles {
		// Validate the complete layout before starting any downloads. File
		// sizes are placeholders until the content has passed SHA-256.
		m := bundle.Manifest{Name: b.Name, Version: b.Version, Pipelines: []bundle.File{}, RequiredNodes: b.RequiredNodes}
		m.DependsOn, _ = b.dependencyIDs(provisional)
		for _, p := range b.Pipelines {
			if !filepath.IsLocal(p) {
				return nil, fmt.Errorf("%s: 管线须在运行时资源目录之下", b.Name)
			}
			buf, err := readPipeline(filepath.Join(assetDir, p))
			if err != nil {
				return nil, fmt.Errorf("%s 管线 %s: %w", b.Name, p, err)
			}
			var d model.PipelineInput
			dec := json.NewDecoder(bytes.NewReader(buf))
			dec.DisallowUnknownFields()
			if dec.Decode(&d) != nil || dec.Decode(&struct{}{}) != io.EOF || d.Provider != model.ProviderComfyUI {
				return nil, fmt.Errorf("%s: 需要 ComfyUI 管线 JSON", p)
			}
			if !slices.Contains(cfg.Profile.Kinds, string(d.Kind)) {
				return nil, fmt.Errorf("%s: 管线类型不在 runtime.comfyui.kinds 中", p)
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
				if token != "" && slices.Contains(credentials, token) {
					return nil, fmt.Errorf("%s: 不得将内部凭据作为上游 token", b.Name)
				}
			}
			if _, err := s.downloadURL(); err != nil {
				return nil, fmt.Errorf("%s (%s): %w", b.Name, s.Path, err)
			}
			if bundle.RuntimePath(s.Path) {
				if s.Path != profile.Portable || profile.RuntimeSHA256 != "" && profile.RuntimeSHA256 != s.SHA256 {
					return nil, fmt.Errorf("%s: 运行时必须与 runtime.comfyui.portable 一致且版本唯一", b.Name)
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
		m = m.WithRevision()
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
	if onDemand {
		c.wanted = make(map[string]map[string]bool)
		c.wake = make(chan struct{}, 1)
		clear(c.pending)
	}
	if err = c.layout(!onDemand); err != nil {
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

func (c *Catalog) report(name, msg string) {
	c.mu.Lock()
	if c.wake == nil || len(c.wanted[name]) > 0 {
		c.pending[name] = msg
	}
	c.mu.Unlock()
}

// One sequential producer bounds network and disk load; only verified files
// are published. A broken upstream must not prevent other packs from loading.
func (c *Catalog) Run(ctx context.Context, log *slog.Logger) {
	first := true
	for {
		// Requests already queued will be seen in this pass. Only wake again
		// for requests arriving during or after the pass.
		select {
		case <-c.wake:
		default:
		}
		retry := false
		for i, b := range c.cfg.bundles {
			if ctx.Err() != nil {
				return
			}
			c.mu.Lock()
			_, done := c.ready[b.Name]
			wanted := c.wake == nil || len(c.wanted[b.Name]) > 0
			deps, missing := b.dependencyIDs(c.ready)
			job := ctx
			if !done && wanted && missing == "" {
				job, c.cancel = context.WithCancel(ctx)
				c.fetching = b.Name
			}
			c.mu.Unlock()
			if done || (!wanted && (!first || missing != "")) {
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
				if !wanted {
					// On startup rediscover complete local caches without fetching
					// or creating anything for unassigned packages.
					m.Files[j].Size, err = c.localSize(ctx, s)
					if err != nil {
						break
					}
					continue
				}
				c.report(b.Name, "检查或下载 "+s.Path)
				m.Files[j].Size, err = c.cache(job, s)
				if err != nil {
					if job.Err() != nil {
						break
					}
					retry = true
					c.report(b.Name, s.Path+"："+err.Error()+"，稍后重试")
					log.Warn("资源缓存失败", "bundle", b.Name, "file", s.Path, "error", err)
					break
				}
			}
			c.mu.Lock()
			if wanted {
				c.cancel()
				c.fetching, c.cancel = "", nil
			}
			if err != nil {
				c.mu.Unlock()
				continue
			}
			m = m.WithRevision()
			c.ready[b.Name] = m
			delete(c.pending, b.Name)
			delete(c.wanted, b.Name)
			c.mu.Unlock()
			log.Info("Server 资源包已就绪", "bundle", b.Name, "version", b.Version)
		}
		first = false
		var next <-chan time.Time
		if retry {
			next = time.After(2 * time.Minute)
		} else if c.wake == nil {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-c.wake:
		case <-next:
		}
	}
}

func (c *Catalog) Snapshot() State {
	out := State{Offers: []bundle.Manifest{}, PipelineDescriptions: map[string]string{}, PipelineAliases: map[string]string{}}
	if c == nil {
		return out
	}
	profile := c.Profile()
	out.Profile = &profile
	c.mu.RLock()
	defer c.mu.RUnlock()
	for _, m := range c.choicesLocked() {
		if msg := c.pending[m.Name]; msg != "" {
			out.Pending = append(out.Pending, m.Name+"："+msg)
		}
		if _, ready := c.ready[m.Name]; ready {
			out.Offers = append(out.Offers, m)
		} else if c.wake != nil {
			out.Uncached = append(out.Uncached, m)
		} else {
			continue
		}
		for _, p := range m.Pipelines {
			out.PipelineDescriptions[p.SHA256] = c.pipelines[p.SHA256].definition.Description
			if alias := c.pipelines[p.SHA256].definition.Alias; alias != "" {
				out.PipelineAliases[p.SHA256] = alias
			}
		}
	}
	return out
}

// A Client token alone is insufficient: require a live deployment grant
// for this exact target and digest. Serve only content from the ready set.
func (c *Catalog) Serve(w http.ResponseWriter, r *http.Request, d bundle.Deployment, ticket, digest string) {
	proof := bundle.ServerBlobProof(ticket, d.ID, d.Target, digest)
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
			// The request supplies a digest, never a filesystem path.
			root, err := os.OpenRoot(c.dir)
			if err != nil {
				http.NotFound(w, r)
				return
			}
			defer root.Close()
			file, info, err := openAsset(root, f.Path)
			if err != nil {
				http.NotFound(w, r)
				return
			}
			defer file.Close()
			c.mu.RLock()
			verified := c.verified[f.Path]
			c.mu.RUnlock()
			if info.Size() != f.Size || !sameFile(verified, info) {
				http.Error(w, "cache changed", 409)
				return
			}
			http.ServeContent(w, r, digest, time.Time{}, file)
			return
		}
	}
	http.NotFound(w, r)
}
