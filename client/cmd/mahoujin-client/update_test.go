package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"mahoujin/client/internal/config"
	"mahoujin/client/internal/heartbeat"
	"mahoujin/client/internal/transport"
	"mahoujin/client/internal/update"
	"mahoujin/contracts/bundle"
)

func TestUpdateTrialSurvivesBootstrap(t *testing.T) {
	// The updater locates its trial directory relative to the actual executable.
	const attempt = "attempt-bootstrap"
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if os.Getenv("MAHOUJIN_UPDATE_TRIAL") != attempt {
		candidate := filepath.Join(t.TempDir(), "mahoujin-client")
		if runtime.GOOS == "windows" {
			candidate += ".exe"
		}
		data, err := os.ReadFile(exe)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(candidate, data, 0700); err != nil {
			t.Fatal(err)
		}
		cmd := exec.CommandContext(t.Context(), candidate, "-test.run=^TestUpdateTrialSurvivesBootstrap$")
		cmd.Env = append(os.Environ(), "MAHOUJIN_UPDATE_TRIAL="+attempt)
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("trial: %v\n%s", err, output)
		}
		return
	}
	stage := filepath.Join(filepath.Dir(exe), "updates", attempt)
	if err := os.MkdirAll(stage, 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var h heartbeat.Payload
		if err := json.NewDecoder(r.Body).Decode(&h); err != nil || h.Software == nil {
			t.Errorf("invalid heartbeat: %v", err)
			cancel()
			return
		}
		if h.Sync != nil && h.Software.State == "idle" {
			cancel() // The first idle heartbeat must follow a committed trial.
			return
		}
		if h.Software.State != "verifying" {
			t.Errorf("lost trial on heartbeat: %+v", h.Software)
			cancel()
			return
		}
		if h.Sync == nil {
			b := bundle.Bootstrap{Profile: bundle.DefaultProfile()}
			b.Proof = b.ExpectedProof(h.ClientID, h.Hello)
			json.NewEncoder(w).Encode(transport.HeartbeatResult{Bootstrap: &b})
			return
		}
		control := bundle.Control{}
		control.Proof = control.ExpectedProof(h.ClientID, h.Hello)
		json.NewEncoder(w).Encode(transport.HeartbeatResult{Sync: &control, RestartReady: true})
	}))
	defer server.Close()
	go func() {
		for ctx.Err() == nil {
			if ready, err := os.ReadFile(filepath.Join(stage, "ready")); err == nil && string(ready) == update.Version {
				if err := os.WriteFile(filepath.Join(stage, "accepted"), nil, 0600); err != nil {
					cancel()
				}
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()
	err = runClient(ctx, slog.New(slog.DiscardHandler), clientConfig{
		ServerURL: server.URL, Token: "test", ClientID: "trial", HostID: "host", Listen: "127.0.0.1:0",
		Interval: 200 * time.Millisecond, NvidiaSMI: "missing-nvidia-smi", Policy: &config.Client{ComfyUIDir: t.TempDir()},
	})
	if err != nil || ctx.Err() != context.Canceled {
		t.Fatalf("bootstrap verification failed: %v, %v", err, ctx.Err())
	}
	if _, err := os.Stat(stage); !os.IsNotExist(err) {
		t.Fatalf("trial did not commit: %v", err)
	}
}
