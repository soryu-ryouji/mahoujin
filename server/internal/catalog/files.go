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
	c.paths = make(map[string][]string)
	files := make(map[string]source)
	for _, b := range c.cfg.bundles {
		for _, s := range b.Files {
			key := strings.ToLower(s.Path)
			if prev, ok := files[key]; ok {
				if prev.Path != s.Path || prev.SHA256 != s.SHA256 {
					return fmt.Errorf("资源路径冲突：%s 与 %s", prev.Path, s.Path)
				}
				continue
			}
			files[key] = s
			c.paths[s.SHA256] = append(c.paths[s.SHA256], s.Path)
		}
	}
	for name := range files {
		for dir := path.Dir(name); dir != "."; dir = path.Dir(dir) {
			if _, ok := files[strings.TrimSuffix(dir, ".part")]; ok {
				return fmt.Errorf("资源路径与目录冲突：%s", dir)
			}
		}
	}
	if err := os.MkdirAll(c.dir, 0700); err != nil {
		return err
	}
	root, err := os.OpenRoot(c.dir)
	if err != nil {
		return err
	}
	defer root.Close()
	for _, s := range files {
		if err := assetParents(root, s.Path, true); err != nil {
			return fmt.Errorf("准备资源目录 %s: %w", s.Path, err)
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
func (c *Catalog) verify(ctx context.Context, root *os.Root, name, digest string) (os.FileInfo, error) {
	f, info, err := openAsset(root, name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	c.mu.RLock()
	for _, other := range c.paths[digest] {
		if sameFile(c.verified[other], info) {
			c.mu.RUnlock()
			return info, nil
		}
	}
	c.mu.RUnlock()
	h := sha256.New()
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		_, err = io.CopyN(h, f, 4<<20)
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, errors.New("读取资源文件失败")
		}
	}
	if after, err := f.Stat(); err != nil || !sameFile(info, after) {
		return nil, errors.New("资源文件在校验期间发生改变")
	}
	if info.Size() == 0 || fmt.Sprintf("%x", h.Sum(nil)) != digest {
		return nil, errDigestMismatch
	}
	return info, nil
}

var errDigestMismatch = errors.New("SHA-256 不匹配")

// Link (rather than rename) so a concurrent manual import is never overwritten.
func publish(root *os.Root, from, to string, verified os.FileInfo) error {
	if assetParents(root, from, false) != nil || assetParents(root, to, false) != nil {
		return errors.New("资源目录已改变")
	}
	info, err := root.Lstat(from)
	if err != nil || !info.Mode().IsRegular() || !sameFile(verified, info) {
		return errors.New("已校验的资源发生改变")
	}
	if err := os.Link(filepath.Join(root.Name(), from), filepath.Join(root.Name(), to)); err != nil {
		return errors.New("无法创建资源硬链接，请检查目标是否已存在、权限及文件系统支持")
	}
	return nil
}
