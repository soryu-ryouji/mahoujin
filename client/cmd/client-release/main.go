// client-release builds a versioned Client and its content-addressed manifest.
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"mahoujin/client"
	"mahoujin/contracts/release"
)

func main() {
	expected := flag.String("version", "", "兼容旧命令：仅核对版本，不能覆盖 client/version.toml")
	platform := flag.String("platform", runtime.GOOS+"-"+runtime.GOARCH, "目标平台")
	out := flag.String("out", "", "Server 的 client-updates 目录或本地暂存目录")
	flag.Parse()
	if flag.NArg() != 0 {
		flag.Usage()
		os.Exit(2)
	}
	if err := publish(*expected, *platform, *out); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// Read the source tree that go build will consume, even when the publishing
// tool itself was compiled before the version bump.
func sourceVersion() (string, error) {
	data, err := os.ReadFile("version.toml")
	if err != nil {
		return "", fmt.Errorf("请在 client 目录中发布：%w", err)
	}
	return client.ParseVersion(data)
}

func publish(expected, platform, out string) error {
	if out == "" || !release.ValidPlatform(platform) {
		return errors.New("请指定 -out 和有效的 -platform")
	}
	version, err := sourceVersion()
	if err != nil {
		return err
	}
	if expected != "" && expected != version {
		return fmt.Errorf("-version 与 client/version.toml 中的 %s 不一致，请移除该参数", version)
	}
	dir := filepath.Join(out, platform)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("更新发布目录无效或为链接")
	}
	manifestPath := filepath.Join(dir, "latest.json")
	var previous release.Manifest
	if old, e := release.ReadManifest(manifestPath); e == nil {
		if old.Platform != platform {
			return errors.New("现有清单与发布平台不匹配")
		}
		previous = old
		if !release.Newer(version, old.Version) {
			return fmt.Errorf("请递增 client/version.toml 中的版本，发布版本必须高于 %s", old.Version)
		}
	} else if !os.IsNotExist(e) {
		return e
	}
	// Never consider files that appeared while this build was running.
	before, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	temp, err := os.MkdirTemp(dir, ".publish-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(temp)
	exe := filepath.Join(temp, "client.bin")
	target, arch, _ := strings.Cut(platform, "-")
	cmd := exec.Command("go", "build", "-trimpath", "-o", exe, "./cmd/mahoujin-client")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS="+target, "GOARCH="+arch)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err = cmd.Run(); err != nil {
		return err
	}
	if current, e := sourceVersion(); e != nil || current != version {
		return errors.New("构建期间 client/version.toml 发生变化，请重新发布")
	}
	f, err := os.Open(exe)
	if err != nil {
		return err
	}
	h := sha256.New()
	n, err := io.Copy(h, f)
	f.Close()
	if err != nil {
		return err
	}
	m := release.Manifest{Version: version, Platform: platform, Size: n, SHA256: hex.EncodeToString(h.Sum(nil))}
	if !m.Valid() {
		return errors.New("构建产物超出大小限制")
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	meta := filepath.Join(temp, "latest.json")
	if err = os.WriteFile(meta, b, 0644); err != nil {
		return err
	}
	if latest, e := release.ReadManifest(manifestPath); (e != nil && !os.IsNotExist(e)) || latest != previous {
		return errors.New("构建期间发布清单发生变化，请检查后重试")
	}
	if err = os.Rename(exe, filepath.Join(dir, m.SHA256+".bin")); err != nil {
		return err
	}
	if err = os.Rename(meta, manifestPath); err != nil {
		return err
	}
	if previous.SHA256 != "" {
		if err := pruneReleases(dir, before, m, previous.SHA256); err != nil {
			fmt.Fprintln(os.Stderr, "发布已完成，清理历史版本失败：", err)
		}
	}
	fmt.Println("已发布", platform, version, dir)
	return nil
}
