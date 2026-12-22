// Package client embeds the public configuration example for init-config.
package client

import _ "embed"

//go:embed mahoujin-client.example.toml
var ConfigTemplate string
