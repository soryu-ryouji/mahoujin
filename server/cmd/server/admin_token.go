package main

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
)

// The former shared token may already be installed on every workstation.
// Never promote it (or a personal CLI credential) to an administrator.
func resolveAdminToken(logger *slog.Logger, options commandOptions, dataDir, webDir string) (string, error) {
	if webDir != "" {
		root, err := filepath.Abs(webDir)
		if err != nil {
			return "", err
		}
		if rel, err := filepath.Rel(root, dataDir); err == nil && filepath.IsLocal(rel) {
			return "", fmt.Errorf("data_dir 不能位于 Web 静态目录内")
		}
	}
	legacy := false
	for _, old := range options.legacyTokens {
		if old != "" {
			legacy = true
			if options.token == old {
				return "", fmt.Errorf("admin_token 不得复用旧共享凭据或个人 API 凭据")
			}
		}
	}
	if legacy {
		logger.Warn("旧共享 token、--token 和 MAHOUJIN_API_TOKEN 已停止用于 Server 登录，请改用个人凭据")
	}
	token := options.token
	if token == "" {
		path := filepath.Join(dataDir, "admin.token")
		info, err := os.Lstat(path)
		switch {
		case os.IsNotExist(err):
			if !legacy && !isLoopbackAddress(options.address) {
				return "", fmt.Errorf("监听非回环地址时请配置 admin_token 或 MAHOUJIN_ADMIN_TOKEN")
			}
			if options.checkConfig {
				logger.Info("首次启动将生成独立的内置管理员凭据", "path", path)
				return "", nil
			}
			if err := os.MkdirAll(dataDir, 0o750); err != nil {
				return "", err
			}
			var key [32]byte
			rand.Read(key[:])
			token = hex.EncodeToString(key[:])
			f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
			if err != nil {
				return "", err
			}
			_, writeErr := f.WriteString(token + "\n")
			closeErr := f.Close()
			if writeErr != nil {
				return "", writeErr
			}
			if closeErr != nil {
				return "", closeErr
			}
		case err != nil:
			return "", err
		case !info.Mode().IsRegular() || info.Size() > 128:
			return "", fmt.Errorf("管理员凭据文件异常，请检查 %s", path)
		default:
			b, err := os.ReadFile(path)
			if err != nil {
				return "", err
			}
			token = strings.TrimSpace(string(b))
			if _, err := hex.DecodeString(token); len(token) != 64 || err != nil {
				return "", fmt.Errorf("管理员凭据文件格式错误，请检查 %s", path)
			}
		}
		logger.Info("内置管理员凭据文件仅供服务器管理员读取", "path", path)
	}
	if token == options.clientToken {
		return "", fmt.Errorf("admin_token 和 client_token 必须不同，不能将管理权限授予执行机")
	}
	if strings.HasPrefix(token, "mj_") {
		return "", fmt.Errorf("admin_token 不得使用个人凭据前缀")
	}
	return token, nil
}
