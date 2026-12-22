// Package peer installs signed ComfyUI Server assignments with optional LAN cache acceleration.
package peer

import (
	"context"
	"crypto/hmac"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"mahoujin/client/internal/resource"
	"mahoujin/client/provider/comfyui"
	"mahoujin/client/worker"
	"mahoujin/contracts/bundle"
	"mahoujin/contracts/model"
)

type installed struct {
	Manifest    bundle.Manifest       `json:"manifest"`
	Definitions []model.PipelineInput `json:"definitions"`
}

type Manager struct {
	id           string
	base         []resource.Resource
	index        int
	cfg          *resource.Sync
	key          []byte
	serverURL    string
	clientToken  string
	startRuntime func(context.Context) error
	root         *os.Root
	dir          string
	log          *slog.Logger
	wg           sync.WaitGroup
	mu           sync.Mutex
	inventory    bundle.Inventory
	restoring    bool
	grants       []bundle.Grant
	expires      time.Time
	active       []installed
	candidate    []installed
	cancel       context.CancelFunc
	finished     chan struct{}
	session      string
	cacheMu      sync.Mutex
	cache        map[string]fingerprint
}

func New(ctx context.Context, id, token string, resources []resource.Resource, log *slog.Logger) (*Manager, error) {
	for i, r := range resources {
		if len(resources) != 1 || r.Sync == nil || r.Sync.Bootstrap == nil || r.Sync.Bootstrap.Profile.ID != r.ID || !r.Enabled || len(r.Definitions) != 0 {
			return nil, errors.New("执行资源必须来自 Server 运行配置")
		}
		s := r.Sync
		key := os.Getenv(s.KeyEnv)
		if len(strings.TrimSpace(key)) < 32 || strings.TrimSpace(key) == token {
			return nil, errors.New("client.key_env 需指定独立的至少 32 字节共享密钥环境变量")
		}
		if err := os.MkdirAll(s.Root, 0700); err != nil {
			return nil, err
		}
		root, err := os.OpenRoot(s.Root)
		if err != nil {
			return nil, fmt.Errorf("打开 Client 的 ComfyUI 数据目录: %w", err)
		}
		m := &Manager{
			id: id, base: resources, index: i, cfg: s, key: []byte(key), root: root, log: log, cache: map[string]fingerprint{},
			inventory: bundle.Inventory{
				Resource: r.ID, AcceptFrom: s.AcceptFrom, ShareCache: s.ShareCache,
				ProfileID: s.Bootstrap.Profile.Digest(), TrustedCode: s.TrustedCode, ExternalPython: s.PluginPython != "",
			},
			clientToken: token,
		}
		// Do not put private manifests, hash caches or partial data in input/,
		// output/ or an executable custom_nodes directory.
		m.dir = filepath.Join(".mahoujin", id, r.ID)
		if err = m.load(ctx); err != nil {
			if ctx.Err() != nil {
				root.Close()
				return nil, fmt.Errorf("同步目录初始化失败: %w", err)
			}
			// Never run a partially verified cache. Keep the client reachable
			// for a repair plan; the normal no-overwrite checks still apply.
			m.log.Warn("缓存未通过复查，等待 Server 重新分配", "error", err)
			m.active = nil
			m.inventory.Installed = nil
			m.restoring = false
		}
		return m, nil
	}
	return nil, nil
}

// The caller cancels the parent context and stops HTTP serving before Close.
func (m *Manager) Close() { m.wg.Wait(); m.root.Close() }

// Only the locally configured endpoint may receive the Client token. A
// heartbeat can nominate an untrusted mirror but never a new Server URL.
func (m *Manager) ConfigureServer(url string, start func(context.Context) error) {
	m.serverURL = url
	m.startRuntime = start
}

func (m *Manager) mac(fields ...string) string { return bundle.MAC(m.key, fields...) }

func (m *Manager) trusted(b bundle.Manifest) bool {
	if !m.cfg.PluginPins.Allows(b) || !m.cfg.TrustedCode && len(b.Plugins()) != 0 {
		return false
	}
	for _, f := range b.Files {
		if bundle.RuntimePath(f.Path) && (!m.cfg.TrustedCode || f.SHA256 != m.cfg.RuntimeSHA256 || f.Path != m.cfg.Bootstrap.Profile.Portable) {
			return false
		}
	}
	return b.Valid() && hmac.Equal([]byte(b.Signature), []byte(m.mac("manifest-v1", bundle.Server, b.Revision)))
}

func (m *Manager) load(ctx context.Context) error {
	if err := m.ensureDir(m.dir); err != nil {
		return err
	}
	if raw, err := m.readPrivate("index.json"); err == nil {
		var c map[string]fingerprint
		if json.Unmarshal(raw, &c) == nil && c != nil {
			m.cache = c
		}
	}
	raw, err := m.readPrivate("active.json")
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if err = json.Unmarshal(raw, &m.active); err != nil {
		return err
	}
	boot := m.cfg.Bootstrap
	var ids []string
	for _, it := range m.active {
		ids = append(ids, it.Manifest.Revision)
	}
	if !bundle.SameIDs(ids, boot.Assigned) && !bundle.SameIDs(ids, boot.Activating) {
		m.log.Warn("忽略未经当前 Server 授权的本地清单，保留文件供后续复用")
		m.active = nil
		return nil
	}
	for _, item := range m.active {
		b := item.Manifest
		if !m.trusted(b) || len(item.Definitions) != len(b.Pipelines) {
			return errors.New("已安装资源包未获信任或清单损坏")
		}
		for j, p := range item.Definitions {
			pub, err := p.Publication()
			if err != nil || pub.Digest != b.Pipelines[j].SHA256 || pub.Name != b.Pipelines[j].Path {
				return errors.New("已安装管线摘要错误")
			}
		}
		for _, f := range b.Files {
			got, err := m.fileInfo(ctx, f.Path)
			if err != nil || got != f {
				return fmt.Errorf("已安装文件缺失或发生变化：%s", f.Path)
			}
			if bundle.RuntimePath(f.Path) {
				if err := m.checkPortable(f); err != nil {
					return err
				}
			}
		}
		if err := m.checkInstalledPlugins(b); err != nil {
			return err
		}
		m.inventory.Installed = append(m.inventory.Installed, b.Revision)
	}
	m.restoring = len(installedDefinitions(m.active)) != 0 || len(requiredNodes(m.active)) != 0
	return checkDependencies(m.active)
}

// Every activation is a complete Server lock, including dependencies.
func checkDependencies(items []installed) error {
	present := make(map[string]bool, len(items))
	for _, item := range items {
		present[item.Manifest.Revision] = true
	}
	for _, item := range items {
		for _, id := range item.Manifest.DependsOn {
			if !present[id] {
				return problem("资源包 " + item.Manifest.Name + " 依赖缺失或版本不符，请将关联包一起部署")
			}
		}
	}
	return nil
}

func requiredNodes(items []installed) []string {
	var nodes []string
	for _, p := range items {
		nodes = append(nodes, p.Manifest.RequiredNodes...)
	}
	return nodes
}

func installedDefinitions(items []installed) []model.PipelineInput {
	var defs []model.PipelineInput
	for _, item := range items {
		defs = append(defs, item.Definitions...)
	}
	return defs
}

// A restart can change the ComfyUI environment independently of the signed
// files. Check it asynchronously so cold start does not stop heartbeats.
func (m *Manager) CheckRestored(ctx context.Context) {
	if m == nil || !m.restoring {
		return
	}
	defs := installedDefinitions(m.active)
	nodes := requiredNodes(m.active)
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		var last string
		for {
			err := comfyui.CheckDeployment(ctx, m.base[m.index].BaseURL, defs, nodes...)
			m.mu.Lock()
			if err == nil {
				m.restoring = false
			}
			waiting := m.restoring
			m.mu.Unlock()
			if !waiting || ctx.Err() != nil {
				return
			}
			if last != err.Error() {
				last = err.Error()
				m.log.Warn("等待已安装资源包就绪", "error", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(10 * time.Second):
			}
		}
	}()
}

// A portable installation may start only if its archive is assigned.
func (m *Manager) WaitForDeployment() bool {
	for _, it := range m.active {
		for _, f := range it.Manifest.Files {
			if bundle.RuntimePath(f.Path) {
				return false
			}
		}
	}
	return true
}

func (m *Manager) Advertise(rs []model.ClientResource) []model.ClientResource {
	if m == nil {
		return rs
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.restoring {
		rs = slices.Clone(rs)
		rs[m.index].Enabled = false
	}
	return rs
}

func (m *Manager) resources(packages []installed) []resource.Resource {
	rs := slices.Clone(m.base)
	r := &rs[m.index]
	r.Definitions = nil
	for _, p := range packages {
		r.Definitions = append(r.Definitions, p.Definitions...)
	}
	return rs
}

func (m *Manager) Resources() []resource.Resource { return m.resources(m.active) }

func (m *Manager) Status() *bundle.Inventory {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	v := m.inventory
	if v.Status != nil {
		s := *v.Status
		v.Status = &s
	}
	return &v
}

func (m *Manager) fail(err error) {
	m.log.Warn("资源部署失败", "error", err)
	msg := "部署失败，请检查本机文件权限和可用空间"
	var safe problem
	if errors.As(err, &safe) {
		msg = string(safe)
	}
	m.inventory.Status.State = "failed"
	m.inventory.Status.Message = msg
	m.candidate = nil
}

type problem string

func (p problem) Error() string { return string(p) }

// Disconnected pauses a network transfer before its bounded retries turn a
// lost connection into a terminal failure. Reconfirm the plan on the next
// heartbeat; keep partial files and never discard a pending activation ACK.
func (m *Manager) Disconnected() {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.grants = nil
	s := m.inventory.Status
	if s != nil && m.cancel != nil && (s.State == "checking" || s.State == "downloading") {
		m.cancel()
		m.session = ""
	}
}

// Advance is called only on the heartbeat goroutine. An acknowledged drain
// is required even though activation swaps the worker without restarting it.
func (m *Manager) Advance(ctx context.Context, c *bundle.Control, host, token string) *worker.Worker {
	if m == nil {
		return nil
	}
	if c == nil {
		c = &bundle.Control{}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.grants = c.Grants
	m.expires = time.Now().Add(35 * time.Second)
	p, s := c.Pull, m.inventory.Status
	// A new server session invalidates all old proofs, even when the
	// persisted deployment ID is unchanged. Resume from verified files.
	if p == nil || s == nil || s.ID != p.ID || m.session != p.Token {
		if m.cancel != nil {
			m.cancel()
			m.session = ""
			select {
			case <-m.finished:
				m.cancel = nil
			default:
				return nil
			}
		}
		m.candidate = nil
		if p == nil {
			m.inventory.Status = nil
			return nil
		}
		m.session = p.Token
		m.inventory.Status = &bundle.Status{ID: p.ID, State: "checking"}
		validSource := m.serverURL != "" &&
			(p.Mirror == "" && p.Endpoint == "" || bundle.LAN(p.Endpoint) && slices.Contains(m.cfg.AcceptFrom, p.Mirror))
		if !bundle.Name.MatchString(p.ID) || p.Resource != m.inventory.Resource || !validSource || (len(p.Manifests) == 0) != p.Clear || len(p.Manifests) > 32 || p.Token == "" {
			m.fail(problem("部署清单、缓存或目标无效"))
			return nil
		}
		job, cancel := context.WithCancel(ctx)
		m.cancel = cancel
		m.finished = make(chan struct{})
		m.wg.Add(1)
		go func() {
			defer m.wg.Done()
			defer close(m.finished)
			candidate, err := m.prepare(job, p)
			m.mu.Lock()
			defer m.mu.Unlock()
			if job.Err() != nil {
				return
			}
			if err != nil {
				m.fail(err)
				return
			}
			m.candidate = candidate
			m.inventory.Status.State = "draining"
		}()
		return nil
	}
	if s.State != "draining" || c.Activate != s.ID {
		return nil
	}
	// Draining may have taken hours. Do not publish files replaced or
	// removed during that time, and never re-hash large files on a heartbeat.
	for _, item := range m.candidate {
		if err := m.checkInstalledPlugins(item.Manifest); err != nil {
			m.fail(err)
			return nil
		}
		for _, f := range item.Manifest.Files {
			if !m.unchanged(f) {
				m.fail(problem("激活前文件已变化，请重新部署：" + f.Path))
				return nil
			}
		}
	}
	w, err := worker.New(m.id, host, token, m.resources(m.candidate))
	if err != nil {
		m.fail(problem("管线名称冲突或不符合本机资源策略"))
		return nil
	}
	if err = m.writePrivate("active.json", m.candidate); err != nil {
		m.fail(err)
		return nil
	}
	m.active = m.candidate
	m.restoring = false
	m.candidate = nil
	m.inventory.Installed = nil
	for _, b := range m.active {
		m.inventory.Installed = append(m.inventory.Installed, b.Manifest.Revision)
	}
	s.State = "complete"
	s.Message = ""
	m.log.Info("已启用中心分配的资源包", "resource_id", p.Resource, "count", len(m.active))
	return w
}
