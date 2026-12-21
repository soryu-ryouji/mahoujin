package bundle

import (
	"path/filepath"
	"regexp"
	"strings"
)

// Plugins are executable. This separate namespace is only for Server
// downloads, not peer publications or arbitrary files in custom_nodes.
var wheelName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_+.]*-[A-Za-z0-9][A-Za-z0-9_+.]*-([0-9][A-Za-z0-9_.]*-)?[a-zA-Z0-9_.]+-[a-zA-Z0-9_.]+-[a-zA-Z0-9_.]+\.whl$`)

func PluginName(p string) string {
	if !strings.HasPrefix(p, "plugins/") || len(p) > 240 || !filepath.IsLocal(p) {
		return ""
	}
	parts := strings.Split(p, "/")
	if len(parts) != 3 || !Name.MatchString(parts[1]) || strings.HasSuffix(parts[1], ".") || strings.HasSuffix(strings.ToLower(parts[1]), ".disabled") {
		return ""
	}
	if parts[2] != "plugin.zip" && !wheelName.MatchString(parts[2]) {
		return ""
	}
	return parts[1]
}

type PluginPins map[string]string

func (pins PluginPins) Valid() bool {
	if len(pins) > 256 {
		return false
	}
	seen := map[string]bool{}
	for p, d := range pins {
		name := PluginName(p)
		low := strings.ToLower(p)
		if name == "" || !Digest.MatchString(d) || seen[low] || pins["plugins/"+name+"/plugin.zip"] == "" {
			return false
		}
		seen[low] = true
	}
	return true
}

func (m Manifest) Plugins() PluginPins {
	var pins PluginPins
	for _, f := range m.Files {
		if PluginName(f.Path) == "" {
			continue
		}
		if pins == nil {
			pins = PluginPins{}
		}
		pins[f.Path] = f.SHA256
	}
	return pins
}

// Match both names and digests, including the complete set of wheels. A
// sender cannot swap filenames or omit part of a locally approved lock.
func (pins PluginPins) Allows(m Manifest) bool {
	files := m.Plugins()
	if len(files) == 0 {
		return true
	}
	for p, d := range files {
		if pins[p] != d {
			return false
		}
	}
	for p, d := range pins {
		if files["plugins/"+PluginName(p)+"/plugin.zip"] != "" && files[p] != d {
			return false
		}
	}
	return true
}
