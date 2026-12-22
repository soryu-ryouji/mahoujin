// Package deploy installs the bundled Server configuration without starting it.
package deploy

import (
	"crypto/ed25519"
	"crypto/rand"
	"embed"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
)

// Embed only public configuration, never a local secrets/ or data/ directory.
//
//go:embed mahoujin.toml
var lanConfig string

//go:embed runtime.toml
var runtimeConfig string

//go:embed assets/comfyui/models.sha256 assets/comfyui/pipelines/*/*.pipeline.json
var resources embed.FS

const monitorConfig = `# Mahoujin Server · 仅监控。使用 init-config --comfyui 可在新目录创建完整部署。
host = "127.0.0.1"
port = 8080
data_dir = "./data"
`

func secret() string {
	var b [32]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// Init writes the main TOML last, so a partial installation isn't discoverable.
// A full deployment must never overwrite a customized catalog or rotate trust keys.
func Init(path string, comfyUI, force bool) (err error) {
	if comfyUI && force {
		return fmt.Errorf("--comfyui 不支持 --force，请在新目录初始化，避免覆盖资源目录和密钥")
	}
	if info, statErr := os.Lstat(path); statErr == nil {
		if !info.Mode().IsRegular() || !force {
			return fmt.Errorf("目标已存在：%s", path)
		}
	} else if !os.IsNotExist(statErr) {
		return statErr
	}
	root := filepath.Dir(path)
	if err := os.MkdirAll(root, 0o755); err != nil {
		return err
	}
	config := monitorConfig
	if comfyUI {
		config = lanConfig
		runtimePath := filepath.Join(root, "runtime.toml")
		if err := writeConfig(runtimePath, runtimeConfig, false); err != nil {
			return err
		}
		defer func() {
			if err != nil {
				os.Remove(runtimePath)
			}
		}()
		for _, name := range []string{"secrets", "assets/comfyui"} {
			dir := filepath.Join(root, name)
			if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
				return err
			}
			if err := os.Mkdir(dir, 0o700); err != nil {
				return fmt.Errorf("需要全新的 %s 目录：%w", dir, err)
			}
			defer func() {
				if err != nil {
					os.RemoveAll(dir)
				}
			}()
		}
		if err := os.CopyFS(root, resources); err != nil {
			return err
		}
		if err := writeKeys(filepath.Join(root, "secrets")); err != nil {
			return err
		}
	}
	config += fmt.Sprintf("\n# 管理 API 与 Client 分别使用独立凭据。仅将 client_token 交给执行机。\ntoken = %q\nclient_token = %q\n", secret(), secret())
	return writeConfig(path, config, force)
}

func writeKeys(dir string) error {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "catalog.ed25519"), priv.Seed(), 0o600); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "catalog.pub"), []byte(base64.StdEncoding.EncodeToString(pub)), 0o600); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "sync.key"), []byte(secret()), 0o600)
}

func writeConfig(path, text string, force bool) error {
	// Replace rather than truncate on --force: don't inherit world-readable permissions.
	var f *os.File
	var err error
	if force {
		f, err = os.CreateTemp(filepath.Dir(path), ".mahoujin-*")
	} else {
		f, err = os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	}
	if err != nil {
		return err
	}
	_, err = f.WriteString(text)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil && force {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		os.Remove(f.Name())
	}
	return err
}
