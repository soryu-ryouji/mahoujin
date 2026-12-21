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

[[resources]]
id = "comfyui-main"
name = "GPU PC 01 / ComfyUI"
provider = "comfyui"
base_url = "http://127.0.0.1:8188"

# 可选：随 Client 启动本机资源。已运行则复用，--once 和停用的资源不启动。
# Windows 便携版示例：改好安装路径后取消下面两行的注释。端口须与 base_url 一致。
# start_dir = 'D:\Tools\ComfyUI'
# start_command = ['.\python_embeded\python.exe', '-s', 'ComfyUI\main.py', '--windows-standalone-build', '--disable-auto-launch', '--listen', '127.0.0.1', '--port', '8188']

# 默认自动发现 API Format 工作流。同时使用本地管线文件时启用下列两项。
# pipeline_files = ["manual-sfx.pipeline.json"]
# auto_pipelines = true

# 可选。省略 kinds 时开放驱动支持的所有类型。
# kinds = ["image", "audio", "3d"]
# allow_file_upload = true

# 可选：局域网接收端，取消注释前需在本资源设置 auto_pipelines = false。
# 同步密钥与 token 分开配置，accept_from 使用源 Client 的 client_id。
# 运行时与插件需额外的本机授权；plugin_python 和 plugin_pins 见 examples/comfyui/server-target.toml。
# [resources.sync]
# root = 'D:\Tools\ComfyUI\ComfyUI'
# key_env = 'MAHOUJIN_SYNC_KEY'
# accept_server = true     # 从 Server 目录部署，不需要其他 Client
# share_cache = false      # 允许为其他节点提供已装的 Server 文件时改为 true
# accept_from = ['gpu-a']  # 可选：可信直传来源

# 可在同一 Client 增加云端资源，也可仅保留下方资源作为独立 API 执行机。
# 网关需实现 contracts/pipelines.md 中的异步 HTTP Job 协议。
# [[resources]]
# id = "studio"
# provider = "http-job"
# base_url = "https://studio.example.com/v1"
# token_env = "STUDIO_TOKEN"
# capacity = 3
# kinds = ["audio"]
# pipeline_files = ["http-job-voice.pipeline.json"]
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
