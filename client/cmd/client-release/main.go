// client-release runs on the build machine. Only its output directory is
// distributed to the Server. Never copy the signing key to the release tree.
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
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

	"mahoujin/contracts/release"
)

func main() {
	key := flag.String("key", "", "构建机私钥文件路径")
	init := flag.Bool("init-key", false, "首次创建签名密钥并打印公钥")
	catalog := flag.Bool("init-catalog-key", false, "创建独立的 Server 目录签名密钥并打印公钥")
	version := flag.String("version", "", "发布版本，例如 1.0.1")
	platform := flag.String("platform", runtime.GOOS+"-"+runtime.GOARCH, "目标平台")
	out := flag.String("out", "", "Server 的 client-updates 目录或本地暂存目录")
	flag.Parse()
	if flag.NArg() != 0 || (*key == "" && (*init || *catalog)) {
		flag.Usage()
		os.Exit(2)
	}
	var err error
	if *catalog {
		err = keygen(*key, "server_public_key")
	} else if *init {
		err = keygen(*key, "update_public_key")
	} else {
		err = publish(*key, *version, *platform, *out)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func keygen(path, field string) error {
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(key.Seed())
	if e := f.Close(); err == nil {
		err = e
	}
	if err == nil {
		fmt.Printf("%s = %q\n", field, base64.StdEncoding.EncodeToString(pub))
	}
	return err
}

func publish(keyPath, version, platform, out string) error {
	if out == "" || !release.ValidPlatform(platform) || !release.Newer(version, "0.0.0") {
		return errors.New("请指定 -out、有效的 -platform 和递增的 -version x.y.z")
	}
	var seed []byte
	if keyPath != "" {
		var err error
		seed, err = os.ReadFile(keyPath)
		if err != nil {
			return err
		}
		if len(seed) != ed25519.SeedSize {
			return errors.New("签名私钥格式错误")
		}
	}
	dir := filepath.Join(out, platform)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	manifestPath := filepath.Join(dir, "latest.json")
	if old, e := release.ReadManifest(manifestPath); e == nil {
		if !release.Newer(version, old.Version) {
			return fmt.Errorf("发布版本必须高于 %s", old.Version)
		}
	} else if !os.IsNotExist(e) {
		return e
	}
	temp, err := os.MkdirTemp(dir, ".publish-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(temp)
	exe := filepath.Join(temp, "client.bin")
	target, arch, _ := strings.Cut(platform, "-")
	cmd := exec.Command("go", "build", "-trimpath", "-ldflags", "-X mahoujin/client/internal/update.Version="+version, "-o", exe, "./cmd/mahoujin-client")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS="+target, "GOARCH="+arch)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err = cmd.Run(); err != nil {
		return err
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
	if len(seed) > 0 {
		m.Sign(ed25519.NewKeyFromSeed(seed))
	}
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
	if err = os.Rename(exe, filepath.Join(dir, m.SHA256+".bin")); err != nil {
		return err
	}
	if err = os.Rename(meta, manifestPath); err != nil {
		return err
	}
	fmt.Println("已发布", platform, version, dir)
	return nil
}
