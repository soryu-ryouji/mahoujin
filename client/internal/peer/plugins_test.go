package peer

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"mahoujin/client/internal/resource"
	"mahoujin/contracts/bundle"
)

func pluginFile(t *testing.T, s *resource.Sync, path string, entries map[string]string) bundle.File {
	t.Helper()
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	for name, text := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = w.Write([]byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	full := filepath.Join(s.Root, path)
	if err := os.MkdirAll(filepath.Dir(full), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, b.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	s.PluginPins[path] = fmt.Sprintf("%x", sha256.Sum256(b.Bytes()))
	return bundle.File{Path: path, Size: int64(b.Len()), SHA256: s.PluginPins[path]}
}

func TestPluginDeployment(t *testing.T) {
	t.Setenv("TEST_SYNC", strings.Repeat("m", 32))
	var registered atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/object_info" {
			t.Errorf("unexpected request %s", r.URL.Path)
		}
		if registered.Load() {
			fmt.Fprint(w, `{"TestLoader":{}}`)
		} else {
			fmt.Fprint(w, `{}`)
		}
	}))
	defer srv.Close()
	s := &resource.Sync{Root: t.TempDir(), KeyEnv: "TEST_SYNC", TrustedCode: true, AcceptFrom: []string{"other"}, PluginPins: bundle.PluginPins{}}
	f := pluginFile(t, s, "plugins/Test/plugin.zip", map[string]string{"Test-abc/__init__.py": "# test", "Test-abc/install.py": "raise Exception()"})
	r := resource.Resource{ID: "gpu", Provider: "comfyui", Enabled: true, BaseURL: srv.URL, Sync: s, Start: &resource.Start{}}
	m := manager(t, "target", r)
	if !m.WaitForDeployment() {
		t.Fatal("started before bootstrap")
	}
	pack := bundle.Manifest{Name: "test", Version: "v1", RequiredNodes: []string{"TestLoader"}, Files: []bundle.File{f}}
	pack.Revision = pack.ID()
	pack.Signature = m.mac("manifest-v1", bundle.Server, pack.Revision)
	m.cfg.PluginPins[f.Path] = strings.Repeat("0", 64)
	if m.trusted(pack) {
		t.Fatal("wrong pin accepted")
	}
	m.cfg.PluginPins[f.Path] = f.SHA256
	other := pack
	other.Pipelines = []bundle.File{{Path: "test", Size: 1, SHA256: f.SHA256}}
	other.Revision = other.ID()
	other.Signature = m.mac("manifest-v1", "other", other.Revision)
	if m.trusted(other) {
		t.Fatal("accepted independent peer plugin")
	}
	dir := filepath.Join(s.Root, "custom_nodes/Test")
	m.ConfigureServer(srv.URL, func(context.Context) error {
		t.Error("plugin alone must not start a portable runtime")
		if body, err := os.ReadFile(filepath.Join(dir, "__init__.py")); err != nil || string(body) != "# test" {
			return fmt.Errorf("started before plugin was installed")
		}
		return nil
	})
	c := &bundle.Control{Pull: &bundle.Pull{ID: "plan", Token: "ticket", Resource: "gpu", Manifests: []bundle.Manifest{pack}}}
	m.Advance(t.Context(), c, "host", "token")
	m.wg.Wait()
	if st := m.Status().Status; st.State != "failed" || !strings.Contains(st.Message, "TestLoader") || len(m.active) != 0 {
		t.Fatal(st)
	}
	registered.Store(true)
	c.Pull.ID = "retry"
	m.Advance(t.Context(), c, "host", "token")
	m.wg.Wait()
	if st := m.Status().Status; st.State != "draining" || st.Reused != f.Size {
		t.Fatal(st)
	}
	c.Activate = "retry"
	if m.Advance(t.Context(), c, "host", "token") == nil {
		t.Fatal(m.Status().Status)
	}
	s.Bootstrap.Assigned = []string{pack.Revision}
	restored := manager(t, "target", r)
	if !restored.restoring || !restored.WaitForDeployment() {
		t.Fatal("plugin-only bundle skipped readiness after restart")
	}
	probe, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	restored.CheckRestored(probe)
	restored.wg.Wait()
	if restored.restoring {
		t.Fatal("plugin not restored")
	}
	c.Activate = ""
	c.Pull.ID = "drain"
	m.Advance(t.Context(), c, "host", "token")
	m.wg.Wait()
	if st := m.Status().Status; st.State != "draining" {
		t.Fatal(st)
	}
	if err := os.Remove(filepath.Join(dir, pluginMarker)); err != nil {
		t.Fatal(err)
	}
	c.Activate = "drain"
	if m.Advance(t.Context(), c, "host", "token") != nil || m.Status().Status.State != "failed" {
		t.Fatal("plugin removed during drain")
	}
	c.Pull.ID = "conflict"
	m.Advance(t.Context(), c, "host", "token")
	m.wg.Wait()
	if st := m.Status().Status; st.State != "failed" || !strings.Contains(st.Message, "拒绝覆盖") {
		t.Fatal(st)
	}
}

func TestModelOnlyDoesNotRequirePluginInterpreter(t *testing.T) {
	t.Setenv("TEST_SYNC", strings.Repeat("m", 32))
	s := &resource.Sync{Root: t.TempDir(), KeyEnv: "TEST_SYNC", TrustedCode: true, PluginPins: bundle.PluginPins{"plugins/demo/plugin.zip": strings.Repeat("b", 64)}}
	m := manager(t, "target", resource.Resource{ID: "gpu", Provider: "comfyui", BaseURL: "http://127.0.0.1:8188", Enabled: true, Sync: s, Start: &resource.Start{}})
	m.ConfigureServer("http://127.0.0.1:1", func(context.Context) error { t.Error("unexpected launch"); return nil })
	if err := m.ensureDir("models/vae"); err != nil {
		t.Fatal(err)
	}
	const name = "models/vae/model.safetensors"
	if err := os.WriteFile(filepath.Join(s.Root, name), []byte("demo"), 0600); err != nil {
		t.Fatal(err)
	}
	f, err := m.fileInfo(t.Context(), name)
	if err != nil {
		t.Fatal(err)
	}
	b := bundle.Manifest{Name: "model", Version: "1", Files: []bundle.File{f}}
	b.Revision = b.ID()
	b.Signature = m.mac("manifest-v1", bundle.Server, b.Revision)
	m.Advance(t.Context(), &bundle.Control{Pull: &bundle.Pull{Resource: "gpu", ID: "plan", Token: "ticket", Manifests: []bundle.Manifest{b}}}, "host", "token")
	m.wg.Wait()
	if status := m.Status().Status; status.State != "draining" {
		t.Fatal(status)
	}
}

func TestPluginSafety(t *testing.T) {
	t.Setenv("TEST_SYNC", strings.Repeat("m", 32))
	for _, extra := range []string{"../escape.py", "prestartup_script.py", pluginMarker, pluginDeps + "/bad.py", "broken-wheel", "changed-zip"} {
		t.Run(extra, func(t *testing.T) {
			s := &resource.Sync{Root: t.TempDir(), KeyEnv: "TEST_SYNC", TrustedCode: true, PluginPins: bundle.PluginPins{}}
			m := manager(t, "target", resource.Resource{ID: "gpu", Enabled: true, Sync: s})
			f := pluginFile(t, s, "plugins/demo/plugin.zip", map[string]string{"__init__.py": "", extra: "bad"})
			files := map[string]bundle.File{f.Path: f}
			if extra == "broken-wheel" {
				w := pluginFile(t, s, "plugins/demo/foo-1-py3-none-any.whl", map[string]string{"../invalid": "bad"})
				files[w.Path] = w
				s.PluginPython = filepath.Join(s.Root, "python")
			}
			plans, err := m.planPlugins(files)
			if err != nil {
				t.Fatal(err)
			}
			if extra == "changed-zip" {
				if err := os.WriteFile(filepath.Join(s.Root, f.Path), []byte("changed"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if err := m.installPlugins(t.Context(), plans); err == nil {
				t.Fatal("unsafe plugin installed")
			}
			if _, err := m.root.Stat("custom_nodes/demo"); !os.IsNotExist(err) {
				t.Fatal("partial plugin exposed")
			}
		})
	}
}

// No network or third-party fixtures. Exercise real pip when installed, with
// a synthetic wheel that declares a dependency which must never be resolved.
func TestOfflineWheel(t *testing.T) {
	python, err := exec.LookPath("python")
	if err != nil || exec.Command(python, "-I", "-B", "-m", "pip", "--version").Run() != nil {
		t.Skip("Python with pip not available")
	}
	t.Setenv("TEST_SYNC", strings.Repeat("m", 32))
	s := &resource.Sync{Root: t.TempDir(), KeyEnv: "TEST_SYNC", TrustedCode: true, PluginPins: bundle.PluginPins{}, PluginPython: python}
	f := pluginFile(t, s, "plugins/demo/plugin.zip", map[string]string{"__init__.py": "# example", "requirements.txt": "not-a-real-package"})
	w := pluginFile(t, s, "plugins/demo/mjfixture-1.0-py3-none-any.whl", map[string]string{
		"mjfixture/__init__.py":            "value = 123\n",
		"mjfixture-1.0.dist-info/METADATA": "Metadata-Version: 2.1\nName: mjfixture\nVersion: 1.0\nRequires-Dist: missing-offline-dependency\n",
		"mjfixture-1.0.dist-info/WHEEL":    "Wheel-Version: 1.0\nRoot-Is-Purelib: true\nTag: py3-none-any\n",
		"mjfixture-1.0.dist-info/RECORD":   "mjfixture/__init__.py,,\nmjfixture-1.0.dist-info/RECORD,,\n",
	})
	m := manager(t, "target", resource.Resource{ID: "gpu", Enabled: true, Sync: s})
	plans, err := m.planPlugins(map[string]bundle.File{f.Path: f, w.Path: w})
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PIP_TARGET", filepath.Join(s.Root, "unexpected"))
	if err = m.installPlugins(t.Context(), plans); err != nil {
		t.Fatal(err)
	}
	if _, err := m.root.Stat("unexpected"); !os.IsNotExist(err) {
		t.Fatal("used inherited pip environment")
	}
	cmd := exec.Command(python, "-I", "-B", "-c", `import runpy;runpy.run_path('prestartup_script.py');import mjfixture;assert mjfixture.value == 123 and '.mahoujin-deps' in mjfixture.__file__`)
	cmd.Dir = filepath.Join(s.Root, "custom_nodes/demo")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	s.PluginPython = ""
	if err = m.installPlugins(t.Context(), plans); err != nil {
		t.Fatalf("reinstalled pinned wheel: %v", err)
	}
}
