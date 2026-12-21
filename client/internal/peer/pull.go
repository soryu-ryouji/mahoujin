package peer

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"mahoujin/client/provider/comfyui"
	"mahoujin/contracts/bundle"
	"mahoujin/contracts/model"
)

type transfer struct {
	*Manager
	pull *bundle.Pull
	http *http.Client
}

func (t transfer) progress(state string, added, reused int64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	s := t.inventory.Status
	s.State = state
	s.Done += added
	s.Reused += reused
}

// Keep requests bounded so a dead/stalled peer doesn't monopolize a slot.
// Retries start exactly at the requested offset, including after partial reads.
func (t transfer) fetch(ctx context.Context, f bundle.File, offset, n int64, dst io.Writer) error {
	p := t.pull
	if p.Source == bundle.Server && p.Mirror != "" && strings.Contains(f.Path, "/") {
		// Buffer just one bounded chunk: a failed mirror must not leave a
		// partial prefix in the destination before the Server fallback.
		var buf bytes.Buffer
		buf.Grow(int(n))
		probe, cancel := context.WithTimeout(ctx, 25*time.Second)
		err := t.request(probe, f, offset, n, &buf, false)
		cancel()
		if err == nil {
			_, err = buf.WriteTo(dst)
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// A grant can take one heartbeat to reach a mirror. Retry an HTTP
		// miss on the next chunk, but don't repeatedly dial a dead host.
		var network *url.Error
		if errors.As(err, &network) || errors.Is(err, context.DeadlineExceeded) {
			p.Mirror = ""
		}
	}
	return t.request(ctx, f, offset, n, dst, p.Source == bundle.Server)
}

func (t transfer) request(ctx context.Context, f bundle.File, offset, n int64, dst io.Writer, central bool) error {
	p := t.pull
	addr := p.Endpoint + bundle.Prefix + f.SHA256
	if central {
		addr = t.serverURL + bundle.ServerPrefix + p.ID + "/" + f.SHA256
	}
	req, err := http.NewRequestWithContext(ctx, "GET", addr, nil)
	if err != nil {
		return err
	}
	if central {
		req.Header.Set("Authorization", "Bearer "+t.clientToken)
		req.Header.Set("X-Mahoujin-Proof", t.mac("server-blob-v1", p.Token, p.ID, t.id, f.SHA256))
	} else {
		peer := p.Source
		if p.Source == bundle.Server {
			peer = p.Mirror
		}
		req.Header.Set("Authorization", t.proof(p.Token, peer, t.id, f.SHA256, time.Now().Unix()/60))
	}
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", offset, offset+n-1))
	res, err := t.http.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != 206 || res.ContentLength != n || res.Header.Get("Content-Range") != fmt.Sprintf("bytes %d-%d/%d", offset, offset+n-1, f.Size) {
		return fmt.Errorf("直传范围响应无效 (HTTP %d)", res.StatusCode)
	}
	_, err = io.CopyN(dst, res.Body, n)
	return err
}

func (t transfer) retry(ctx context.Context, fn func() error) error {
	for i := 0; ; i++ {
		err := fn()
		if err == nil {
			return nil
		}
		if i == 5 {
			t.log.Warn("资源直传失败", "error", err)
			if t.pull.Source == bundle.Server {
				return problem("Server 缓存下载失败，请检查中心连接和部署授权")
			}
			return problem("直传失败，请检查局域网 worker、共享密钥和两机时钟")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Duration(1<<i) * time.Second):
		}
	}
}

func (t transfer) pipeline(ctx context.Context, f bundle.File) (model.PipelineInput, error) {
	// The active set has already passed signature and publication checks.
	for _, item := range t.active {
		if i := slices.Index(item.Manifest.Pipelines, f); i >= 0 {
			return item.Definitions[i], nil
		}
	}
	var data bytes.Buffer
	var d model.PipelineInput
	err := t.retry(ctx, func() error { data.Reset(); return t.fetch(ctx, f, 0, f.Size, &data) })
	if err != nil {
		return d, err
	}
	if fmt.Sprintf("%x", sha256.Sum256(data.Bytes())) != f.SHA256 {
		return d, problem("管线文件校验失败")
	}
	dec := json.NewDecoder(&data)
	dec.DisallowUnknownFields()
	if dec.Decode(&d) != nil || d.Name != f.Path || d.Provider != model.ProviderComfyUI {
		return d, problem("管线定义无效")
	}
	pub, err := d.Publication()
	if err != nil || pub.Digest != f.SHA256 {
		return d, problem("管线定义与发布摘要不一致")
	}
	return d, nil
}

func (t transfer) stage(ctx context.Context, f bundle.File) error {
	name := filepath.Join(t.dir, f.SHA256+".part")
	if err := t.ensureDir(t.dir); err != nil {
		return err
	}
	if fi, err := t.root.Lstat(name); err == nil && !fi.Mode().IsRegular() {
		return errors.New("无效的暂存文件")
	}
	out, err := t.root.OpenFile(name, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer out.Close()
	offset, err := out.Seek(0, io.SeekEnd)
	resumed := offset
	usingMirror := t.pull.Mirror != ""
	if err != nil {
		return err
	}
	if offset > f.Size {
		return problem("暂存文件大小异常")
	}
	t.progress("downloading", offset, offset)
	for offset < f.Size {
		n := min(bundle.ChunkSize, f.Size-offset)
		err = t.retry(ctx, func() error {
			if _, err := out.Seek(offset, io.SeekStart); err != nil {
				return err
			}
			return t.fetch(ctx, f, offset, n, out)
		})
		if err != nil {
			return err
		}
		offset += n
		t.progress("downloading", n, 0)
	}
	t.progress("verifying", 0, 0)
	if err := out.Sync(); err != nil {
		return err
	}
	if _, err = out.Seek(0, io.SeekStart); err != nil {
		return err
	}
	digest, err := hash(ctx, out)
	if err != nil {
		return err
	}
	if err = out.Close(); err != nil {
		return err
	}
	if digest != f.SHA256 {
		if err := t.root.Remove(name); err != nil {
			return err
		}
		if t.pull.Source == bundle.Server && (usingMirror || resumed > 0) {
			t.progress("downloading", -f.Size, -resumed)
			t.pull.Mirror = ""
			return t.stage(ctx, f)
		}
		return problem("文件摘要不一致，已丢弃损坏的分片")
	}
	return nil
}

// Hard-link only a fully verified, closed staging file on the same volume.
// Unlike Rename this cannot replace a new file created by a concurrent user.
func (t transfer) install(f bundle.File) error {
	name := filepath.FromSlash(f.Path)
	if err := t.ensureDir(filepath.Dir(name)); err != nil {
		return err
	}
	part := filepath.Join(t.dir, f.SHA256+".part")
	if err := t.checkPath(part, false); err != nil {
		return err
	}
	if err := os.Link(filepath.Join(t.cfg.Root, part), filepath.Join(t.cfg.Root, name)); err != nil {
		return err
	}
	fi, err := t.root.Lstat(name)
	if err != nil {
		return err
	}
	t.cacheMu.Lock()
	t.cache[f.Path] = fingerprint{f, fi.ModTime().UnixNano()}
	t.cacheMu.Unlock()
	return nil
}

func (m *Manager) prepare(ctx context.Context, p *bundle.Pull) ([]installed, error) {
	local := *p
	t := transfer{m, &local, &http.Client{Timeout: 2 * time.Minute, Transport: &http.Transport{DisableCompression: true, MaxConnsPerHost: 2}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	defer t.http.CloseIdleConnections()
	candidate := slices.Clone(m.active)
	files := map[string]bundle.File{}
	var totalJSON int64
	var count int
	for _, b := range p.Manifests {
		if !m.trusted(p.Source, b) {
			return nil, problem("资源包签名或清单无效，请检查同步密钥")
		}
		item := installed{Source: p.Source, Manifest: b}
		for _, f := range b.Pipelines {
			totalJSON += f.Size
			count++
			if totalJSON > 16<<20 || count > 64 {
				return nil, problem("管线定义过多或过大")
			}
			d, err := t.pipeline(ctx, f)
			if err != nil {
				return nil, err
			}
			item.Definitions = append(item.Definitions, d)
		}
		for _, f := range b.Files {
			k := strings.ToLower(f.Path)
			if old, ok := files[k]; ok && old != f {
				return nil, problem("资源包内文件冲突")
			}
			files[k] = f
		}
		i := slices.IndexFunc(candidate, func(old installed) bool { return old.Manifest.Name == b.Name })
		if i < 0 {
			candidate = append(candidate, item)
		} else if candidate[i].Source == p.Source || candidate[i].Manifest.Revision == b.Revision {
			candidate[i] = item
		} else {
			return nil, problem("同名资源包来自不同源")
		}
	}
	if err := checkDependencies(candidate); err != nil {
		return nil, err
	}
	r := m.resources(candidate)[m.index]
	if len(candidate) > 64 {
		return nil, problem("合并后的资源包超过 64 个")
	}
	if len(r.Definitions) > 64 {
		return nil, problem("合并后的管线超过 64 条")
	}
	// Splitting a previously installed bundle requires upgrading its owner,
	// not silently removing it or publishing the same pipeline twice.
	owners := map[string]string{}
	for _, item := range candidate {
		for _, p := range item.Manifest.Pipelines {
			if owner := owners[p.Path]; owner != "" {
				return nil, problem(fmt.Sprintf("管线 %s 同时来自 %s 和 %s，请按原包名升级已安装的包", p.Path, owner, item.Manifest.Name))
			}
			owners[p.Path] = item.Manifest.Name
		}
	}
	for _, d := range m.base[m.index].Definitions {
		if owners[d.Name] != "" {
			return nil, problem("管线与本机配置重名，请检查 pipeline_files：" + d.Name)
		}
		owners[d.Name] = "本机配置"
	}
	for _, d := range r.Definitions {
		if r.Kinds != nil && !slices.Contains(r.Kinds, d.Kind) {
			return nil, problem("管线类型未授权：" + d.Name)
		}
	}
	plugins, err := m.planPlugins(files)
	if err != nil {
		return nil, err
	}
	var missing []bundle.File
	var needed int64
	staged := map[string]bool{}
	for _, f := range files {
		current, err := m.fileInfo(ctx, f.Path)
		switch {
		case os.IsNotExist(err):
			missing = append(missing, f)
			if !staged[f.SHA256] {
				staged[f.SHA256] = true
				needed += f.Size
				if fi, err := m.root.Lstat(filepath.Join(m.dir, f.SHA256+".part")); err == nil && fi.Mode().IsRegular() {
					needed -= min(fi.Size(), f.Size)
				}
			}
		case err != nil:
			return nil, err
		case current != f:
			return nil, problem("存在同名不同内容的文件，已拒绝覆盖：" + f.Path)
		default:
			t.progress("checking", f.Size, f.Size)
		}
	}
	if needed > 0 {
		free, err := freeBytes(m.cfg.Root)
		if err != nil {
			return nil, err
		}
		if uint64(needed) > free {
			return nil, problem("可用空间不足，未开始下载")
		}
	}
	clear(staged)
	for _, f := range missing {
		if staged[f.SHA256] {
			t.progress("downloading", f.Size, f.Size)
			continue
		}
		if err := t.stage(ctx, f); err != nil {
			return nil, err
		}
		staged[f.SHA256] = true
	}
	for _, f := range missing {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := t.install(f); err != nil {
			return nil, err
		}
	}
	for digest := range staged {
		_ = m.root.Remove(filepath.Join(m.dir, digest+".part"))
	}
	m.saveIndex()
	t.progress("verifying", 0, 0)
	// Extract the interpreter first, then install all approved wheels and
	// custom nodes before the first ComfyUI process can scan custom_nodes.
	defs := installedDefinitions(candidate)
	nodes := requiredNodes(candidate)
	// A model-only transfer still works without an installed interpreter.
	start := len(m.cfg.PluginPins) > 0 && (len(defs) > 0 || len(nodes) > 0)
	for _, f := range files {
		if !bundle.RuntimePath(f.Path) {
			continue
		}
		if err := m.extractRuntime(ctx, f); err != nil {
			return nil, err
		}
		start = true
	}
	if err := m.installPlugins(ctx, plugins); err != nil {
		return nil, err
	}
	if start && m.startRuntime != nil && r.Start != nil {
		if err := m.startRuntime(ctx); err != nil {
			return nil, problem("运行时或插件已安装，请检查本机启动配置和 ComfyUI 日志")
		}
	}
	if len(defs) == 0 && len(nodes) == 0 {
		return candidate, nil
	}
	if err := comfyui.CheckDeployment(ctx, r.BaseURL, defs, nodes...); err != nil {
		return nil, problem(err.Error())
	}
	return candidate, nil
}
