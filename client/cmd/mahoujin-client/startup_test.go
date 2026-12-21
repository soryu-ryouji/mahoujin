package main

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"mahoujin/client/internal/resource"
	"mahoujin/client/worker"
	"mahoujin/contracts/model"
)

// Run the test executable as a short-lived launcher. The parent supplies
// the HTTP service separately so it controls when the cold start finishes.
func TestLaunchHelper(t *testing.T) {
	if os.Getenv("TEST_LAUNCH_HELPER") != "1" {
		return
	}
	if os.Getenv("MAHOUJIN_CLIENT_TOKEN") != "" {
		t.Fatal("Client token inherited by child")
	}
	if err := os.WriteFile("started", []byte(os.Args[len(os.Args)-1]), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestColdStartResource(t *testing.T) {
	t.Setenv("TEST_LAUNCH_HELPER", "1")
	t.Setenv("MAHOUJIN_CLIENT_TOKEN", "client-secret")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	addr, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	endpoint := addr.Addr().String()
	addr.Close()
	dir := t.TempDir()
	start := &resource.Start{Dir: dir, Command: []string{exe, "-test.run=^TestLaunchHelper$", "--", "private argument"}}
	resources := []resource.Resource{
		{ID: "local", Provider: "comfyui", Enabled: true, BaseURL: "http://" + endpoint, Start: start, AutoPipelines: true},
		{ID: "external", Provider: "comfyui", Enabled: true, BaseURL: "https://example.test"},
		{ID: "disabled", Provider: "comfyui", BaseURL: "http://localhost", Start: start},
	}
	w, err := worker.New("test", "host", "client-secret", resources)
	if err != nil {
		t.Fatal(err)
	}
	options := clientConfig{Resources: resources, Once: true}
	if p := startResources(t.Context(), slog.Default(), options, w, false); len(p) != 0 {
		t.Fatal("--once started resources")
	}
	options.Once = false
	resources[0].Sync = &resource.Sync{AcceptServer: true}
	if p := startResources(t.Context(), slog.Default(), options, w, true); len(p) != 0 {
		t.Fatal("launched before first plugin installation")
	}
	resources[0].Sync = nil
	var logs bytes.Buffer
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	pending := startResources(ctx, slog.New(slog.NewTextHandler(&logs, nil)), options, w, false)
	if len(pending) != 1 || pending["local"] == nil {
		t.Fatal("expected only the enabled local resource to start")
	}
	for {
		data, err := os.ReadFile(filepath.Join(dir, "started"))
		if err == nil && string(data) == "private argument" {
			break
		}
		select {
		case <-pending["local"]:
			t.Fatal("launcher stopped before readiness")
		case <-ctx.Done():
			t.Fatal("resource was not launched in the configured directory")
		case <-time.After(20 * time.Millisecond):
		}
	}
	full := w.Resources()
	waiting := pending.snapshot(full)
	if waiting[0].Enabled || !waiting[0].AutoPipelines || !waiting[1].Enabled || waiting[2].Enabled || !full[0].Enabled {
		t.Fatalf("unexpected startup snapshot: %+v", waiting)
	}
	listener, err := net.Listen("tcp", endpoint)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/system_stats" {
			t.Errorf("unexpected probe %s", r.URL.Path)
		}
		w.WriteHeader(http.StatusOK)
	})}
	go srv.Serve(listener)
	defer srv.Close()
	select {
	case <-pending["local"]:
	case <-ctx.Done():
		t.Fatal("resource never became ready")
	}
	if !pending.snapshot(full)[0].Enabled || len(pending) != 0 {
		t.Fatal("ready resource not enabled")
	}
	wire, err := json.Marshal(full)
	if err != nil || bytes.Contains(wire, []byte("private argument")) || strings.Contains(logs.String(), "private argument") {
		t.Fatal("launch arguments must stay private")
	}
}

func TestStartSkipsOccupiedPort(t *testing.T) {
	for _, status := range []int{http.StatusOK, http.StatusServiceUnavailable} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			t.Setenv("LOCAL_JOB_TOKEN", "job-secret")
			var called atomic.Bool
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/health" || r.Header.Get("Authorization") != "Bearer job-secret" {
					t.Error("expected authenticated HTTP Job health check")
				}
				if !called.Swap(true) {
					w.WriteHeader(status)
				}
			}))
			defer srv.Close()
			def := model.PipelineInput{Name: "test", Provider: "http-job", Kind: "audio", Description: "test", Config: json.RawMessage(`{"model":"tts"}`)}
			r := resource.Resource{ID: "local", Provider: "http-job", Enabled: true, BaseURL: srv.URL, TokenEnv: "LOCAL_JOB_TOKEN",
				Definitions: []model.PipelineInput{def}, Start: &resource.Start{Command: []string{filepath.Join(t.TempDir(), "missing")}}}
			w, err := worker.New("test", "host", "secret", []resource.Resource{r})
			if err != nil {
				t.Fatal(err)
			}
			var logs bytes.Buffer
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			startResource(ctx, slog.New(slog.NewTextHandler(&logs, nil)), r, w, "")
			if !called.Load() || ctx.Err() != nil || strings.Contains(logs.String(), "启动失败") || !strings.Contains(logs.String(), "已就绪") {
				t.Fatalf("unexpected startup: %s", logs.String())
			}
		})
	}
}
