package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const clientConfigTemplate = `# Mahoujin client 配置（TOML）
# 由 mahoujin-client init-config 生成。相对路径按本文件所在目录解析。

# 必填：Server HTTP(S) 根地址。
server_url = "http://127.0.0.1:8080"

# 必填：与 Server 的 client_token 一致。
token = "替换为 server 的 client token"

# 日志格式可选 console、json，级别可选 debug、info、warn、error。
# log_format = "console"
# log_level = "info"

# 可选：默认使用主机名。
# client_id = "gpu-pc-01"
# host_id = "gpu-pc-01"
# listen = "0.0.0.0:9100"
# advertise_url = "http://192.168.1.11:9100"
# nvidia_smi = "nvidia-smi"
# interval = "5s"

# 可选。填入构建端生成的 Ed25519 公钥即可启用自动更新，需同目录的 updater。
# update_public_key = "..."

# Server 下发资源策略和完整分配。本机不再声明资源、启动命令或管线。
# 设置独立的 MAHOUJIN_SYNC_KEY 环境变量（至少 32 字节）即可接入。
# 未设置密钥且无 [client] 时仅监控。默认在 <client.root>/assets/comfyui/ 安装。
# [client]
# root = '.'
# comfyui_dir = 'D:\Tools\ComfyUI\ComfyUI'  # 可选：复用已有数据目录，直接指向 models/ 的上级
# key_env = 'MAHOUJIN_SYNC_KEY'
# 安装运行时和插件前设置公钥，也可用 MAHOUJIN_SERVER_PUBLIC_KEY。
# server_public_key = "中心目录签名公钥（Base64）"
# share_cache = false
# accept_from = ['gpu-a']
`

// runClientSubcommand handles commands that do not start the client.
func runClientSubcommand(arguments []string) (bool, error) {
	if len(arguments) == 0 {
		return false, nil
	}
	switch arguments[0] {
	case "init-config":
		return true, runInitConfig(arguments[1:])
	default:
		return false, nil
	}
}

func runInitConfig(arguments []string) error {
	flags := flag.NewFlagSet("mahoujin-client init-config", flag.ContinueOnError)
	force := flags.Bool("force", false, "覆盖已存在的配置文件")
	if err := flags.Parse(arguments); err != nil {
		return err
	}
	if flags.NArg() != 1 {
		return fmt.Errorf("用法：mahoujin-client init-config [--force] <配置文件路径或目录>")
	}
	target, err := resolveInitConfigPath(flags.Arg(0), "mahoujin-client.toml")
	if err != nil {
		return err
	}
	if err := writeConfigFile(target, clientConfigTemplate, *force); err != nil {
		return err
	}
	fmt.Printf("已创建 %s\n", target)
	return nil
}

func resolveInitConfigPath(value, defaultName string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", fmt.Errorf("配置路径不能为空")
	}
	if strings.HasSuffix(value, "/") || strings.HasSuffix(value, `\`) {
		return filepath.Join(value, defaultName), nil
	}
	if info, err := os.Stat(value); err == nil && info.IsDir() {
		return filepath.Join(value, defaultName), nil
	}
	return value, nil
}

func writeConfigFile(path, content string, force bool) error {
	path = filepath.Clean(path)
	if info, err := os.Stat(path); err == nil && !info.Mode().IsRegular() {
		return fmt.Errorf("目标不是普通文件：%s", path)
	} else if err == nil && !force {
		return fmt.Errorf("文件已存在：%s；需要覆盖时加 --force", path)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("创建配置目录失败：%w", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		return fmt.Errorf("写入配置失败：%w", err)
	}
	return nil
}
