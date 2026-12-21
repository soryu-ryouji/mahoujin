package bundle

import (
	"strings"
	"testing"
)

func TestPluginLocks(t *testing.T) {
	const zip = "plugins/ComfyUI-GGUF/plugin.zip"
	const wheel = "plugins/ComfyUI-GGUF/gguf-0.19.0-py3-none-any.whl"
	a, b := strings.Repeat("a", 64), strings.Repeat("b", 64)
	pins := PluginPins{zip: a, wheel: b}
	if !pins.Valid() || ValidPath(zip) || ValidPath(wheel) || PluginName("plugins/test/lib-0.2.2-cp313-cp313-win_amd64.whl") != "test" {
		t.Fatal("plugin namespace")
	}
	for _, p := range []string{"custom_nodes/node.py", "plugins/../plugin.zip", "plugins/x.disabled/plugin.zip", "plugins/test/--find-links.whl", "plugins/test/x-1-py3-none-any.whl --trusted-host", "plugins/x/other.zip", "plugins/x/requirements.txt", "plugins/x/sub/plugin.zip", "plugins/x/../../x-1-py3-none-any.whl"} {
		if PluginName(p) != "" {
			t.Errorf("accepted %s", p)
		}
	}
	for _, bad := range []PluginPins{{wheel: b}, {zip: "invalid"}, {zip: a, strings.ToLower(zip): a}} {
		if bad.Valid() {
			t.Fatal(bad)
		}
	}
	m := Manifest{Name: "demo", Version: "v1", Signature: a, Files: []File{{zip, 1, a}, {wheel, 2, b}}, RequiredNodes: []string{"Test"}}
	m.Revision = m.ID()
	if !m.Valid() || !pins.Allows(m) || (PluginPins{zip: a}).Allows(m) || (PluginPins{zip: a, wheel: a}).Allows(m) {
		t.Fatal("lock mismatch")
	}
	inv := Inventory{Resource: "gpu", PluginPins: pins}
	if inv.Valid() {
		t.Fatal("non-server pins accepted")
	}
	inv.AcceptServer = true
	if !inv.Valid() {
		t.Fatal("valid inventory")
	}
	m.Pipelines = []File{{"demo", 4, b}}
	m.Revision = m.ID()
	inv.Offers = []Manifest{m}
	if !m.Valid() || inv.Valid() {
		t.Fatal("peer offered executable content")
	}
	m.Files = m.Files[:1]
	m.Revision = m.ID()
	if !m.Valid() || pins.Allows(m) {
		t.Fatal("omitted pinned wheel")
	}
	m.RequiredNodes = []string{"Other"}
	if m.Valid() {
		t.Fatal("unsigned node names")
	}
	for _, nodes := range [][]string{nil, {" "}, {"Demo", "Demo"}, {"bad\nnode"}} {
		m.RequiredNodes = nodes
		m.Revision = m.ID()
		if m.Valid() {
			t.Fatal("invalid plugin nodes", nodes)
		}
	}
}
