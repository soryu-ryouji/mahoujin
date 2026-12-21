package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const serverConfigTemplate = `# Mahoujin Server 配置（TOML）
# 由 mahoujin init-config 生成。相对路径按本文件所在目录解析。

# HTTP 监听地址。局域网访问改为 0.0.0.0。
host = "127.0.0.1"
port = 8080

# 管理 API token；监听非回环地址时必填。
token = "替换为管理 token"

# 日志格式可选 console、json，级别可选 debug、info、warn、error。
# log_format = "console"
# log_level = "info"

# client 心跳与 执行接口专用 token；必须与每个 client 的 token 一致。
client_token = "替换为节点 token"

# 数据目录（SQLite 和产物）。
data_dir = "./data"

# 可选：前端静态目录；留空使用程序旁的 web/。
# web_dir = "./web"

# 可选：Server 从 GitHub / Hugging Face / PyPI 缓存并分发 ComfyUI、插件、wheel 和模型。
# 参考 server/examples/comfyui/，启用前只保留需要的资源包。
# catalog_file = "comfyui/server-catalog.toml"

# 未配置 catalog_file 时仅接收监控。资源和管线只由 Server 目录下发。
`

// runServerSubcommand handles commands that do not start the server. The bool
// reports whether the arguments were a subcommand, so main can skip flag
// parsing and the server run loop.
func runServerSubcommand(arguments []string) (bool, error) {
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
	flags := flag.NewFlagSet("mahoujin init-config", flag.ContinueOnError)
	force := flags.Bool("force", false, "覆盖已存在的配置文件")
	if err := flags.Parse(arguments); err != nil {
		return err
	}
	if flags.NArg() != 1 {
		return fmt.Errorf("用法：mahoujin init-config [--force] <配置文件路径或目录>")
	}
	target, err := resolveInitConfigPath(flags.Arg(0), "mahoujin.toml")
	if err != nil {
		return err
	}
	if err := writeConfigFile(target, serverConfigTemplate, *force); err != nil {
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
