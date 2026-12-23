// Package config reads the server's TOML configuration file.
package config

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/BurntSushi/toml"
)

const maxConfigFileBytes = 1 << 20

// File is the optional server configuration. Host and Port are pointers so an
// omitted value can fall back to MAHOUJIN_ADDR, flags, or the built-in default.
type File struct {
	LogLevel             string  `toml:"log_level"`
	LogFormat            string  `toml:"log_format"`
	Host                 *string `toml:"host"`
	Port                 *int    `toml:"port"`
	Token                string  `toml:"admin_token"`
	LegacyToken          string  `toml:"token"` // recognized for migration only, never grants access
	ClientToken          string  `toml:"client_token"`
	DataDir              string  `toml:"data_dir"`
	Database             string  `toml:"database"`
	WebDir               string  `toml:"web_dir"`
	RuntimeFile          string  `toml:"runtime_file"`
	HistoryRetentionDays int     `toml:"history_retention_days"`
}

// Load reads and validates a TOML configuration file. Unknown fields are
// rejected so a typo cannot silently change the listening address or tokens.
func Load(path string) (File, error) {
	file, err := os.Open(path)
	if err != nil {
		return File{}, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxConfigFileBytes+1))
	if err != nil {
		return File{}, err
	}
	if len(data) > maxConfigFileBytes {
		return File{}, fmt.Errorf("server 配置 %s 超过 %d 字节", path, maxConfigFileBytes)
	}
	var loaded File
	metadata, err := toml.NewDecoder(bytes.NewReader(data)).Decode(&loaded)
	if err != nil {
		return File{}, fmt.Errorf("解析 server 配置 %s: %w", path, err)
	}
	if undecoded := metadata.Undecoded(); len(undecoded) > 0 {
		keys := make([]string, 0, len(undecoded))
		for _, key := range undecoded {
			keys = append(keys, key.String())
		}
		return File{}, fmt.Errorf("server 配置 %s 包含未知字段：%s", path, strings.Join(keys, ", "))
	}
	if loaded.Port != nil && (*loaded.Port < 1 || *loaded.Port > 65535) {
		return File{}, fmt.Errorf("server 配置 %s 的 port 必须在 1-65535 之间", path)
	}
	if loaded.HistoryRetentionDays < 0 || loaded.HistoryRetentionDays > 36500 {
		return File{}, fmt.Errorf("server 配置 %s 的 history_retention_days 必须在 0-36500 之间", path)
	}
	return loaded, nil
}
