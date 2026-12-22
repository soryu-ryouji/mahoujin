package client

import (
	_ "embed"
	"errors"

	"github.com/BurntSushi/toml"
	"mahoujin/contracts/release"
)

//go:embed version.toml
var versionConfig []byte

// BuildVersion is part of the executable, never read from the installation directory.
func BuildVersion() string {
	v, err := ParseVersion(versionConfig)
	if err != nil {
		panic(err) // a malformed build must never report a fallback version
	}
	return v
}

func ParseVersion(data []byte) (string, error) {
	var cfg struct {
		Version string `toml:"version"`
	}
	meta, err := toml.Decode(string(data), &cfg)
	if err != nil || len(meta.Undecoded()) != 0 || !release.Newer(cfg.Version, "0.0.0") {
		return "", errors.New(`client/version.toml 必须只包含 version = "x.y.z"，版本须高于 0.0.0`)
	}
	return cfg.Version, nil
}
