package catalog

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// Only validated manifest paths reach here. Reserve the final name and its
// partial download before creating directories, including on Windows.
func (c *Catalog) prepareFiles() error {
	return c.layout(true)
}

func (c *Catalog) layout(create bool) error {
	c.paths = make(map[string][]string)
	reserved := make(map[string]string) // case-insensitive name -> original spelling
	for _, b := range c.cfg.bundles {
		for _, p := range b.Pipelines {
			name := filepath.ToSlash(filepath.Clean(p))
			key := strings.ToLower(name)
			if prev, ok := reserved[key]; ok && prev != name {
				return fmt.Errorf("管线路径冲突：%s 与 %s", prev, name)
			}
			reserved[key] = name
		}
	}
	files := make(map[string]string) // exact asset path -> digest
	for _, b := range c.cfg.bundles {
		for _, s := range b.Files {
			if digest, ok := files[s.Path]; ok {
				if digest != s.SHA256 {
					return fmt.Errorf("资源路径冲突：%s 声明了不同的 SHA-256", s.Path)
				}
				continue
			}
			for _, name := range []string{s.Path, s.Path + ".part"} {
				key := strings.ToLower(name)
				if prev, ok := reserved[key]; ok {
					return fmt.Errorf("资源路径冲突：%s 与 %s", prev, name)
				}
				reserved[key] = name
			}
			files[s.Path] = s.SHA256
			c.paths[s.SHA256] = append(c.paths[s.SHA256], s.Path)
		}
	}
	for key, name := range reserved {
		for dir := path.Dir(key); dir != "."; dir = path.Dir(dir) {
			if prev, ok := reserved[dir]; ok {
				return fmt.Errorf("资源路径与目录冲突：%s 与 %s", prev, name)
			}
		}
	}
	if create {
		if err := os.MkdirAll(c.dir, 0700); err != nil {
			return err
		}
	}
	root, err := os.OpenRoot(c.dir)
	if !create && os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	for name := range files {
		if err := assetParents(root, name, create); err != nil && (create || !os.IsNotExist(err)) {
			return fmt.Errorf("准备资源目录 %s: %w", name, err)
		}
	}
	return nil
}

// Reject links even within assets/comfyui: a model path must not redirect
// downloads or reads to another class of assets.
func assetParents(root *os.Root, name string, create bool) error {
	if !filepath.IsLocal(name) || path.Clean(name) != name || strings.Contains(name, `\`) {
		return errors.New("无效的资源路径")
	}
	var dir string
	for _, component := range strings.Split(path.Dir(name), "/") {
		dir = filepath.Join(dir, component)
		info, err := root.Lstat(dir)
		if create && os.IsNotExist(err) {
			if err := root.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
				return err
			}
			info, err = root.Lstat(dir)
		}
		if !create && os.IsNotExist(err) {
			return err
		}
		if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return errors.New("资源目录不可用或包含链接")
		}
	}
	return nil
}

func sameFile(a, b os.FileInfo) bool {
	return a != nil && b != nil && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime()) && os.SameFile(a, b)
}

func openAsset(root *os.Root, name string) (*os.File, os.FileInfo, error) {
	if err := assetParents(root, name, false); err != nil {
		return nil, nil, err
	}
	fi, err := root.Lstat(name)
	if err != nil {
		return nil, nil, err
	}
	if !fi.Mode().IsRegular() || fi.Size() > maxFile {
		return nil, nil, errors.New("无效的资源文件")
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, nil, err
	}
	info, err := f.Stat()
	if err != nil || !sameFile(fi, info) {
		f.Close()
		return nil, nil, errors.New("资源文件已改变")
	}
	return f, info, nil
}

// A verified hard link can be reused without hashing the same model again.
// On a digest mismatch return the snapshot too, so only that exact partial
// file can be resumed or discarded.
func (c *Catalog) verify(ctx context.Context, root *os.Root, name, digest string) (os.FileInfo, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f, info, err := openAsset(root, name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	c.mu.RLock()
	// Pins are immutable for the lifetime of a Catalog. Don't rehash an
	// unchanged multi-GB conflict or interrupted part on every retry.
	if sameFile(c.mismatched[name], info) {
		c.mu.RUnlock()
		return info, errDigestMismatch
	}
	for _, other := range c.paths[digest] {
		if sameFile(c.verified[other], info) {
			c.mu.RUnlock()
			return info, nil
		}
	}
	c.mu.RUnlock()
	h := sha256.New()
	buf := make([]byte, min(info.Size(), 256<<10))
	for left := info.Size(); left > 0; {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		n, err := io.ReadFull(f, buf[:min(left, int64(len(buf)))])
		if err != nil {
			return nil, errors.New("读取资源文件失败")
		}
		h.Write(buf[:n])
		left -= int64(n)
	}
	if after, err := root.Lstat(name); err != nil || !sameFile(info, after) {
		return nil, errors.New("资源文件在校验期间发生改变")
	}
	if info.Size() == 0 || fmt.Sprintf("%x", h.Sum(nil)) != digest {
		c.mu.Lock()
		if c.mismatched == nil {
			c.mismatched = make(map[string]os.FileInfo)
		}
		c.mismatched[name] = info
		c.mu.Unlock()
		return info, errDigestMismatch
	}
	return info, nil
}

var errDigestMismatch = errors.New("SHA-256 不匹配")

func removePart(root *os.Root, part string, expected os.FileInfo) error {
	if err := assetParents(root, part, false); err != nil {
		return err
	}
	current, err := root.Lstat(part)
	if err != nil || !sameFile(expected, current) || root.Remove(part) != nil {
		return errors.New("缓存分片已改变或无法移除")
	}
	return nil
}

// Use root-relative links on Go 1.25+, retaining the Go 1.24 fallback.
func linkAsset(root *os.Root, from, to string) error {
	if r, ok := any(root).(interface{ Link(string, string) error }); ok {
		return r.Link(from, to)
	}
	return os.Link(filepath.Join(root.Name(), from), filepath.Join(root.Name(), to))
}

// Link (rather than rename) so a concurrent manual import is never overwritten.
func publish(root *os.Root, from, to string, verified os.FileInfo) error {
	if assetParents(root, from, false) != nil || assetParents(root, to, false) != nil {
		return errors.New("资源目录已改变")
	}
	info, err := root.Lstat(from)
	if err != nil || !info.Mode().IsRegular() || !sameFile(verified, info) {
		return errors.New("已校验的资源发生改变")
	}
	if err := linkAsset(root, from, to); err != nil {
		if errors.Is(err, os.ErrExist) {
			return os.ErrExist
		}
		return errors.New("无法创建资源硬链接，请检查权限及文件系统支持")
	}
	if current, err := root.Lstat(to); err != nil || !sameFile(verified, current) {
		return errors.New("发布时资源文件已改变")
	}
	return nil
}
