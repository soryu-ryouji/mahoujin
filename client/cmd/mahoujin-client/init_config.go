package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"mahoujin/client"
)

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
	if err := writeConfigFile(target, client.ConfigTemplate, *force); err != nil {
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
