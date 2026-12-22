package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"mahoujin/server/deploy"
)

const initConfigUsage = "mahoujin init-config [--comfyui | --force] <配置文件路径或目录>"

func runServerSubcommand(arguments []string) (bool, error) {
	if len(arguments) == 0 || arguments[0] != "init-config" {
		return false, nil
	}
	return true, runInitConfig(arguments[1:])
}

func runInitConfig(arguments []string) error {
	flags := flag.NewFlagSet("mahoujin init-config", flag.ContinueOnError)
	comfyUI := flags.Bool("comfyui", false, "初始化局域网配置、ComfyUI 管线和密钥（启动后将缓存约 33.8 GiB）")
	force := flags.Bool("force", false, "覆盖基础配置并重新生成 token，不可与 --comfyui 同用")
	if err := flags.Parse(arguments); err != nil {
		return err
	}
	if flags.NArg() != 1 {
		return fmt.Errorf("用法：%s", initConfigUsage)
	}
	target, err := resolveInitConfigPath(flags.Arg(0), defaultConfigName)
	if err != nil {
		return err
	}
	if err := deploy.Init(target, *comfyUI, *force); err != nil {
		return err
	}
	fmt.Printf("已创建 %s，管理与节点 token 已随机生成。\n", target)
	if *comfyUI {
		fmt.Println("已创建 runtime.toml 和 assets/comfyui/。启动后监听 0.0.0.0:8080，完整缓存约 33.8 GiB。")
		fmt.Println("Client 只需配置 client_token；请勿分发管理 token。")
	}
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
