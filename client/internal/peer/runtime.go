package peer

import (
	"archive/zip"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/bodgit/sevenzip"
	"mahoujin/contracts/bundle"
)

// A runtime is executable code, unlike model files. Only the locally pinned
// archive can be unpacked, into a fresh version directory, never over an
// existing installation. Never execute a script or command from a manifest.
func (m *Manager) extractRuntime(ctx context.Context, item bundle.File) error {
	if !m.cfg.AcceptServer || !bundle.RuntimePath(item.Path) || item.SHA256 != m.cfg.RuntimeSHA256 {
		return problem("未授权的 ComfyUI 运行时")
	}
	// --base-directory uses the data root even on a pristine machine.
	for _, dir := range []string{"custom_nodes", "user", "models", "input", "output"} {
		if err := m.ensureDir(dir); err != nil {
			return err
		}
	}
	archive := filepath.FromSlash(item.Path)
	dest := strings.TrimSuffix(archive, filepath.Ext(archive))
	const marker = ".mahoujin-runtime"
	if _, err := m.root.Lstat(dest); err == nil {
		f, err := m.open(filepath.Join(dest, marker))
		if err == nil {
			data, readErr := io.ReadAll(io.LimitReader(f, 65))
			f.Close()
			if readErr == nil && string(data) == item.SHA256 {
				return nil
			}
		}
		return problem("运行时安装目录已存在，拒绝覆盖：" + filepath.ToSlash(dest))
	} else if !os.IsNotExist(err) {
		return err
	}
	f, err := m.open(archive)
	if err != nil {
		return err
	}
	defer f.Close()
	// Never rely on a timestamp-only cache to authorize executable content.
	digest, err := hash(ctx, f)
	if err != nil {
		return err
	}
	if digest != item.SHA256 {
		return problem("运行时压缩包校验失败")
	}
	entries, err := archiveEntries(f, item)
	if err != nil {
		return problem("无法读取运行时压缩包，请检查 7z 或 ZIP 格式")
	}
	if len(entries) == 0 || len(entries) > 300000 {
		return problem("运行时文件数量超出限制")
	}
	var total int64
	for _, e := range entries {
		if !validEntry(e.name) || !(e.mode.IsRegular() || e.mode.IsDir()) || e.size < 0 || e.size > 64<<30-total {
			return problem("运行时压缩包含不安全的路径、链接或超大文件")
		}
		total += e.size
	}
	free, err := freeBytes(m.cfg.Root)
	if err != nil {
		return err
	}
	if uint64(total) > free {
		return problem("解压运行时的磁盘空间不足")
	}
	tmp, err := os.MkdirTemp(filepath.Join(m.cfg.Root, m.dir), "runtime-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	for _, e := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		path := filepath.Join(tmp, filepath.FromSlash(e.name))
		if e.mode.IsDir() {
			if err := os.MkdirAll(path, 0700); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return err
		}
		if err := e.extract(ctx, path); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(tmp, marker), []byte(item.SHA256), 0600); err != nil {
		return err
	}
	if err := m.checkPath(filepath.Dir(dest), false); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(m.cfg.Root, dest))
}

type entry struct {
	name string
	mode fs.FileMode
	size int64
	open func() (io.ReadCloser, error)
}

func archiveEntries(f *os.File, item bundle.File) ([]entry, error) {
	var entries []entry
	if strings.HasSuffix(item.Path, ".7z") {
		z, err := sevenzip.NewReader(f, item.Size)
		if err != nil {
			return nil, err
		}
		for _, v := range z.File {
			name := strings.ReplaceAll(v.Name, `\`, "/")
			entries = append(entries, entry{strings.TrimSuffix(name, "/"), v.Mode(), v.FileInfo().Size(), v.Open})
		}
	} else {
		z, err := zip.NewReader(f, item.Size)
		if err != nil {
			return nil, err
		}
		for _, v := range z.File {
			entries = append(entries, entry{strings.TrimSuffix(v.Name, "/"), v.Mode(), v.FileInfo().Size(), v.Open})
		}
	}
	return entries, nil
}

func validEntry(name string) bool {
	if !fs.ValidPath(name) || name == "." || !filepath.IsLocal(name) || strings.ContainsAny(name, "\\:\x00") || strings.EqualFold(name, ".mahoujin-runtime") {
		return false
	}
	for _, s := range strings.Split(name, "/") {
		if strings.TrimRight(s, ". ") != s {
			return false
		}
	}
	return true
}

func (e entry) extract(ctx context.Context, path string) error {
	in, err := e.open()
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600|e.mode.Perm()&0100)
	if err != nil {
		return err
	}
	left := e.size
	for left > 0 && err == nil {
		if err = ctx.Err(); err != nil {
			break
		}
		var n int64
		n, err = io.CopyN(out, in, min(left, 4<<20))
		left -= n
	}
	if err == nil {
		var extra [1]byte
		if n, end := in.Read(extra[:]); n != 0 || end != io.EOF {
			err = errors.New("运行时文件校验失败")
		}
	}
	return errors.Join(err, out.Close())
}
