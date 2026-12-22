package peer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"mahoujin/contracts/bundle"
)

type fingerprint struct {
	File     bundle.File `json:"file"`
	Modified int64       `json:"modified"`
}

// Refuse symlinks even within the root: a shared input alias must not expose
// private jobs, and a model alias must not redirect installs into custom_nodes.
func (m *Manager) checkPath(name string, create bool) error {
	var part string
	for _, s := range strings.Split(filepath.ToSlash(name), "/") {
		part = filepath.Join(part, s)
		fi, err := m.root.Lstat(part)
		if os.IsNotExist(err) && create {
			if err = m.root.Mkdir(part, 0700); err != nil && !os.IsExist(err) {
				return err
			}
			fi, err = m.root.Lstat(part)
		}
		if err != nil {
			return err
		}
		if fi.Mode()&os.ModeSymlink != 0 || create && !fi.IsDir() {
			return errors.New("同步目录不能包含链接或非目录项")
		}
	}
	return nil
}
func (m *Manager) ensureDir(dir string) error { return m.checkPath(dir, true) }

func (m *Manager) open(name string) (*os.File, error) {
	if err := m.checkPath(name, false); err != nil {
		return nil, err
	}
	fi, err := m.root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, errors.New("不是普通文件")
	}
	return m.root.Open(name)
}

func (m *Manager) readPrivate(name string) ([]byte, error) {
	f, err := m.open(filepath.Join(m.dir, name))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, 64<<20))
}

func (m *Manager) writePrivate(name string, value any) error {
	if err := m.ensureDir(m.dir); err != nil {
		return err
	}
	path := filepath.Join(m.cfg.Root, m.dir, name)
	f, err := os.CreateTemp(filepath.Dir(path), ".pending-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(value)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}

func hash(ctx context.Context, r io.Reader) (string, error) {
	h := sha256.New()
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		_, err := io.CopyN(h, r, 4<<20)
		if err == io.EOF {
			return hex.EncodeToString(h.Sum(nil)), nil
		}
		if err != nil {
			return "", err
		}
	}
}

func (m *Manager) fileInfo(ctx context.Context, path string) (bundle.File, error) {
	var zero bundle.File
	allowedCode := m.cfg.RuntimeSHA256 != "" && path == m.cfg.Bootstrap.Profile.Portable && bundle.RuntimePath(path) ||
		bundle.PluginName(path) != "" && m.cfg.PluginPins[path] != ""
	if !bundle.ValidPath(path) && !allowedCode {
		return zero, errors.New("非法共享路径")
	}
	f, err := m.open(filepath.FromSlash(path))
	if err != nil {
		return zero, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return zero, err
	}
	m.cacheMu.Lock()
	old, ok := m.cache[path]
	m.cacheMu.Unlock()
	if ok && old.Modified == fi.ModTime().UnixNano() && old.File.Size == fi.Size() && old.File.Path == path {
		return old.File, nil
	}
	digest, err := hash(ctx, f)
	if err != nil {
		return zero, err
	}
	current, err := f.Stat()
	if err != nil || current.Size() != fi.Size() || !current.ModTime().Equal(fi.ModTime()) {
		return zero, errors.New("文件在校验中发生改变")
	}
	item := bundle.File{Path: path, Size: fi.Size(), SHA256: digest}
	m.cacheMu.Lock()
	m.cache[path] = fingerprint{item, fi.ModTime().UnixNano()}
	m.cacheDirty = true
	m.cacheMu.Unlock()
	return item, nil
}

func (m *Manager) unchanged(f bundle.File) bool {
	m.cacheMu.Lock()
	entry, ok := m.cache[f.Path]
	m.cacheMu.Unlock()
	if !ok || entry.File != f {
		return false
	}
	file, err := m.open(filepath.FromSlash(f.Path))
	if err != nil {
		return false
	}
	defer file.Close()
	fi, err := file.Stat()
	return err == nil && fi.Size() == f.Size && fi.ModTime().UnixNano() == entry.Modified
}

func (m *Manager) saveIndex() {
	m.cacheMu.Lock()
	defer m.cacheMu.Unlock()
	if !m.cacheDirty {
		return
	}
	if err := m.writePrivate("index.json", m.cache); err != nil {
		m.log.Warn("保存文件索引失败", "error", err)
		return
	}
	m.cacheDirty = false
}
