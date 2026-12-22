package peer

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"mahoujin/contracts/bundle"
)

const (
	pluginMarker = ".mahoujin-plugin"
	pluginDeps   = ".mahoujin-deps"
	pluginHook   = "prestartup_script.py"
	// Keep the base environment first. Do not process .pth files or edit
	// python*._pth/site-packages in the operator's ComfyUI installation.
	hookBody = `import os, sys
sys.path.append(os.path.join(os.path.dirname(__file__), ".mahoujin-deps"))
`
)

type pluginPlan struct {
	python  string
	name    string
	archive bundle.File
	wheels  []bundle.File
}

func (p pluginPlan) dest() string { return filepath.Join("custom_nodes", p.name) }

// The Server profile pins the whole plugin, including all wheels.
// Detect conflicts before downloading potentially large models.
func (m *Manager) planPlugins(files map[string]bundle.File) ([]pluginPlan, error) {
	var plans []pluginPlan
	for _, f := range files {
		name := bundle.PluginName(f.Path)
		if name == "" || !strings.HasSuffix(f.Path, "/plugin.zip") {
			continue
		}
		p := pluginPlan{name: name, archive: f}
		for path, digest := range m.cfg.PluginPins {
			if bundle.PluginName(path) != name {
				continue
			}
			file := files[strings.ToLower(path)]
			if file.Path != path || file.SHA256 != digest {
				return nil, problem("插件授权与清单不一致：" + name)
			}
			if strings.HasSuffix(path, ".whl") {
				p.wheels = append(p.wheels, file)
			}
		}
		if m.cfg.PluginPins[f.Path] == "" || m.cfg.PluginPins[f.Path] != f.SHA256 {
			return nil, problem("插件与 Server 配置的摘要不一致：" + name)
		}
		if _, err := m.hasPlugin(name); err != nil {
			return nil, err
		}
		p.python = m.cfg.PluginPython
		plans = append(plans, p)
	}
	return plans, nil
}

func (m *Manager) pluginLock(name string) ([]byte, bool) {
	pins := bundle.PluginPins{}
	for path, digest := range m.cfg.PluginPins {
		if bundle.PluginName(path) == name {
			pins[path] = digest
		}
	}
	lock, _ := json.Marshal(pins)
	return lock, len(pins) > 1
}

func (m *Manager) checkInstalledPlugins(b bundle.Manifest) error {
	for _, f := range b.Files {
		name := bundle.PluginName(f.Path)
		if name == "" || !strings.HasSuffix(f.Path, "/plugin.zip") {
			continue
		}
		ok, err := m.hasPlugin(name)
		if err != nil {
			return err
		}
		if !ok {
			return problem("已安装插件目录缺失：" + name)
		}
	}
	return nil
}

func (m *Manager) hasPlugin(name string) (bool, error) {
	dir := filepath.Join("custom_nodes", name)
	if err := m.checkPath(dir, false); os.IsNotExist(err) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	conflict := problem("插件目录已存在且不是相同的完整安装，拒绝覆盖：" + name)
	lock, hasWheels := m.pluginLock(name)
	marker, err := m.open(filepath.Join(dir, pluginMarker))
	if err != nil {
		return false, conflict
	}
	defer marker.Close()
	data, err := io.ReadAll(io.LimitReader(marker, int64(len(lock)+1)))
	if err != nil || !bytes.Equal(data, lock) {
		return false, conflict
	}
	paths := []string{"__init__.py"}
	if hasWheels {
		paths = append(paths, pluginDeps, pluginHook)
	}
	for _, path := range paths {
		fi, err := m.root.Lstat(filepath.Join(dir, path))
		if err != nil || (path == pluginDeps && !fi.IsDir()) || (path != pluginDeps && !fi.Mode().IsRegular()) {
			return false, conflict
		}
	}
	return true, nil
}

func (m *Manager) installPlugins(ctx context.Context, plans []pluginPlan) error {
	if len(plans) == 0 {
		return nil
	}
	if err := m.ensureDir("custom_nodes"); err != nil {
		return err
	}
	var tmp string
	// Keep every staging directory outside ComfyUI's module search path.
	// A failed wheel installation must not expose a half-installed plugin.
	staged := make(map[string]string)
	for _, p := range plans {
		if ok, err := m.hasPlugin(p.name); err != nil {
			return err
		} else if ok {
			continue
		}
		if tmp == "" {
			var err error
			tmp, err = os.MkdirTemp(filepath.Join(m.cfg.Root, m.dir), "plugins-*")
			if err != nil {
				return err
			}
			defer os.RemoveAll(tmp)
		}
		work := filepath.Join(tmp, p.name)
		src := filepath.Join(work, "source")
		if err := m.unpack(ctx, p.archive, src, 1<<30); err != nil {
			return err
		}
		// GitHub source ZIPs contain a single repo-commit/ wrapper.
		items, err := os.ReadDir(src)
		if err != nil {
			return err
		}
		if len(items) == 1 && items[0].IsDir() {
			src = filepath.Join(src, items[0].Name())
		}
		if fi, err := os.Lstat(filepath.Join(src, "__init__.py")); err != nil || !fi.Mode().IsRegular() {
			return problem("插件 ZIP 缺少 __init__.py 或目录层级不正确：" + p.name)
		}
		for _, reserved := range []string{pluginMarker, pluginDeps, pluginHook} {
			if _, err := os.Lstat(filepath.Join(src, reserved)); !os.IsNotExist(err) {
				return problem("插件包含保留路径或自带启动脚本：" + p.name)
			}
		}
		if len(p.wheels) > 0 {
			if err := m.installWheels(ctx, p, work, filepath.Join(src, pluginDeps)); err != nil {
				return err
			}
			if err := os.WriteFile(filepath.Join(src, pluginHook), []byte(hookBody), 0600); err != nil {
				return err
			}
		}
		lock, _ := m.pluginLock(p.name)
		if err := os.WriteFile(filepath.Join(src, pluginMarker), lock, 0600); err != nil {
			return err
		}
		staged[p.dest()] = src
	}
	for dest, src := range staged {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := m.checkPath("custom_nodes", false); err != nil {
			return err
		}
		if _, err := m.root.Lstat(dest); !os.IsNotExist(err) {
			return problem("插件目录发生变化，拒绝覆盖：" + dest)
		}
		if err := os.Rename(src, filepath.Join(m.cfg.Root, dest)); err != nil {
			return err
		}
	}
	return nil
}

// pip receives only a locally generated hash lock. Never consume upstream
// requirements.txt, install.py, pip options, indexes or source distributions.
func (m *Manager) installWheels(ctx context.Context, p pluginPlan, work, target string) error {
	if !filepath.IsAbs(p.python) {
		return problem("请在本机配置 plugin_python")
	}
	var lines []string
	var total int64
	for _, wheel := range p.wheels {
		f, err := m.verifiedCode(ctx, wheel)
		if err != nil {
			return err
		}
		_, size, err := checkedEntries(f, wheel, 4<<30-total)
		f.Close()
		if err != nil {
			return err
		}
		total += size
		base := filepath.Base(wheel.Path)
		if err := os.Link(filepath.Join(m.cfg.Root, wheel.Path), filepath.Join(work, base)); err != nil {
			return err
		}
		lines = append(lines, fmt.Sprintf("./%s --hash=sha256:%s\n", base, wheel.SHA256))
	}
	free, err := freeBytes(m.cfg.Root)
	if err != nil {
		return err
	}
	if uint64(2*total) > free {
		return problem("离线安装 wheel 的磁盘空间不足")
	}
	slices.Sort(lines)
	if err := os.WriteFile(filepath.Join(work, "wheels.lock"), []byte(strings.Join(lines, "")), 0600); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	// Avoid deep repo-<commit> paths during installation on Windows.
	cmd := exec.CommandContext(ctx, p.python, "-I", "-B", "-m", "pip",
		"--isolated", "--disable-pip-version-check", "--no-input", "--no-cache-dir",
		"install", "--no-index", "--no-deps", "--only-binary=:all:", "--no-compile",
		"--require-hashes", "--target", "deps", "-r", "wheels.lock")
	cmd.Dir = work
	cmd.Env = []string{"PIP_CONFIG_FILE=" + os.DevNull, "TMPDIR=" + work, "TEMP=" + work, "TMP=" + work}
	// Keep subprocess output local: it can contain absolute paths.
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		m.log.Warn("离线安装插件依赖失败", "plugin", p.name, "error", err, "stderr", stderr.String())
		return problem("离线安装 Python 依赖失败，请检查 plugin_python、pip 和 wheel 平台：" + p.name)
	}
	return os.Rename(filepath.Join(work, "deps"), target)
}
