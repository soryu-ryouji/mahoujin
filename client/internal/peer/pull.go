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
	if p.Mirror != "" && strings.Contains(f.Path, "/") {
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
	return t.request(ctx, f, offset, n, dst, true)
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
		req.Header.Set("X-Mahoujin-Proof", bundle.ServerBlobProof(p.Token, p.ID, t.id, f.SHA256))
	} else {
		req.Header.Set("Authorization", peerAuthorization(p.Token, p.Mirror, t.id, f.SHA256, time.Now().Unix()/60))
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
			return problem("Server 缓存下载失败，请检查中心连接和部署授权")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Duration(1<<i) * time.Second):
		}
	}
}

func (t transfer) pipeline(ctx context.Context, f bundle.File) (model.PipelineInput, error) {
	// The active set has already passed manifest and publication checks.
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

func (t transfer) stage(ctx context.Context, f bundle.File) (localSource, error) {
	if err := ctx.Err(); err != nil {
		return localSource{}, err
	}
	name := filepath.Join(t.dir, f.SHA256+".part")
	if err := t.ensureDir(t.dir); err != nil {
		return localSource{}, err
	}
	previous, err := t.root.Lstat(name)
	flags := os.O_RDWR
	switch {
	case os.IsNotExist(err):
		flags |= os.O_CREATE | os.O_EXCL
	case err != nil:
		return localSource{}, err
	case !previous.Mode().IsRegular() || previous.Size() > f.Size:
		return localSource{}, problem("暂存文件类型或大小异常，请核对分片")
	}
	out, err := t.root.OpenFile(name, flags, 0600)
	if err != nil {
		return localSource{}, err
	}
	defer out.Close()
	info, err := out.Stat()
	if err != nil || !sameSource(t.root, name, info) || previous != nil && !os.SameFile(previous, info) {
		return localSource{}, problem("暂存文件已改变")
	}
	// A crash after installing a hard link can leave a complete part. It is
	// safe to verify that link, but never append to a shared file.
	offset := info.Size()
	if offset > f.Size || previous != nil && offset < f.Size && !singleLink(out, info) {
		return localSource{}, problem("暂存文件已改变或存在硬链接，拒绝续写")
	}
	resumed := offset
	usingMirror := t.pull.Mirror != ""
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
			return localSource{}, err
		}
		offset += n
		t.progress("downloading", n, 0)
	}
	t.progress("verifying", 0, 0)
	if err := out.Sync(); err != nil {
		return localSource{}, err
	}
	if _, err = out.Seek(0, io.SeekStart); err != nil {
		return localSource{}, err
	}
	info, err = out.Stat()
	if err != nil || info.Size() != f.Size {
		return localSource{}, problem("暂存文件大小发生变化")
	}
	digest, err := hash(ctx, out)
	if err != nil {
		return localSource{}, err
	}
	if err = out.Close(); err != nil {
		return localSource{}, err
	}
	if !sameSource(t.root, name, info) {
		return localSource{}, problem("校验期间暂存文件发生变化")
	}
	if digest != f.SHA256 {
		if err := t.root.Remove(name); err != nil {
			return localSource{}, err
		}
		if usingMirror || resumed > 0 {
			t.progress("downloading", -f.Size, -resumed)
			t.pull.Mirror = ""
			return t.stage(ctx, f)
		}
		return localSource{}, problem("文件摘要不一致，已丢弃损坏的分片")
	}
	return localSource{name, info}, nil
}

// Hard-link only verified content. Unlike Rename this cannot replace a
// new file created by a concurrent manual import.
func (t transfer) install(f bundle.File, source localSource) error {
	name := filepath.FromSlash(f.Path)
	if err := t.ensureDir(filepath.Dir(name)); err != nil {
		return err
	}
	if err := t.checkPath(source.path, false); err != nil || !sameSource(t.root, source.path, source.info) {
		return problem("安装前文件发生变化：" + f.Path)
	}
	if err := t.link(source.path, name); err != nil {
		return err
	}
	if !sameSource(t.root, name, source.info) {
		return problem("安装时文件发生变化：" + f.Path)
	}
	t.cacheMu.Lock()
	t.cache[f.Path] = fingerprint{f, source.info.ModTime().UnixNano()}
	t.cacheDirty = true
	t.cacheMu.Unlock()
	return nil
}

func (m *Manager) prepare(ctx context.Context, p *bundle.Pull) ([]installed, error) {
	local := *p
	t := transfer{m, &local, &http.Client{Timeout: 2 * time.Minute, Transport: &http.Transport{DisableCompression: true, MaxConnsPerHost: 2}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	defer t.http.CloseIdleConnections()
	// The Server has already merged the complete desired lock. The old
	// assignment is only a cache for matching, verified blobs.
	var candidate []installed
	names := map[string]bool{}
	files := map[string]bundle.File{}
	var totalJSON int64
	var count int
	for _, b := range p.Manifests {
		if !m.trusted(b) {
			return nil, problem("资源包清单无效或与 Server 下发的资源配置不一致")
		}
		if names[b.Name] {
			return nil, problem("分配中存在同名资源包：" + b.Name)
		}
		names[b.Name] = true
		item := installed{Manifest: b}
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
		candidate = append(candidate, item)
	}
	if err := checkDependencies(candidate); err != nil {
		return nil, err
	}
	r := m.resources(candidate)[m.index]
	owners := map[string]string{}
	for _, item := range candidate {
		for _, p := range item.Manifest.Pipelines {
			if owner := owners[p.Path]; owner != "" {
				return nil, problem(fmt.Sprintf("管线 %s 同时来自 %s 和 %s，请按原包名升级已安装的包", p.Path, owner, item.Manifest.Name))
			}
			owners[p.Path] = item.Manifest.Name
		}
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
	if _, ok := files[strings.ToLower(m.cfg.Bootstrap.Profile.Portable)]; ok && r.Start != nil {
		for i := range plugins {
			plugins[i].python = r.Start.Command[0]
		}
	}
	var missing []bundle.File
	keep := make(map[string]bool)
	for _, f := range files {
		keep[f.SHA256] = true
		current, err := m.fileInfo(ctx, f.Path)
		switch {
		case os.IsNotExist(err):
			missing = append(missing, f)
		case err != nil:
			return nil, err
		case current != f:
			return nil, problem("存在同名不同内容的文件，已拒绝覆盖：" + f.Path)
		default:
			t.progress("checking", f.Size, f.Size)
		}
	}
	m.cleanupScratch(time.Now(), keep)
	sources, err := m.reusableModels(ctx, missing)
	if err != nil {
		return nil, err
	}
	var needed int64
	staged := map[string]bool{}
	for _, f := range missing {
		if _, ok := sources[f.SHA256]; ok || staged[f.SHA256] {
			continue
		}
		staged[f.SHA256] = true
		needed += f.Size
		if fi, err := m.root.Lstat(filepath.Join(m.dir, f.SHA256+".part")); err == nil && fi.Mode().IsRegular() {
			needed -= min(fi.Size(), f.Size)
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
	for _, f := range missing {
		if _, ok := sources[f.SHA256]; ok {
			t.progress("downloading", f.Size, f.Size)
			continue
		}
		source, err := t.stage(ctx, f)
		if err != nil {
			return nil, err
		}
		sources[f.SHA256] = source
	}
	for _, f := range missing {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := t.install(f, sources[f.SHA256]); err != nil {
			return nil, err
		}
	}
	// A previous attempt may have linked files but crashed before unlinking
	// the part. A verified local model can also supersede a partial download.
	if err := m.checkPath(m.dir, false); err != nil {
		return nil, err
	}
	for digest := range keep {
		part := filepath.Join(m.dir, digest+".part")
		if fi, err := m.root.Lstat(part); err == nil && fi.Mode().IsRegular() {
			if err := m.root.Remove(part); err != nil {
				m.log.Warn("移除已安装的分片失败", "error", err)
			}
		}
	}
	m.saveIndex()
	t.progress("verifying", 0, 0)
	// Extract the interpreter first, then install all approved wheels and
	// custom nodes before the first ComfyUI process can scan custom_nodes.
	defs := installedDefinitions(candidate)
	nodes := requiredNodes(candidate)
	// A model-only transfer still works without an installed interpreter.
	start := false
	for _, f := range files {
		if !bundle.RuntimePath(f.Path) {
			continue
		}
		if err := m.extractRuntime(ctx, f); err != nil {
			return nil, err
		}
		if err := m.checkPortable(f); err != nil {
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
