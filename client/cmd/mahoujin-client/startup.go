package main

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"

	"mahoujin/client/internal/resource"
	"mahoujin/client/worker"
	"mahoujin/contracts/model"
)

// Only the heartbeat loop owns this map. Each launcher closes its channel
// when the provider is ready or the startup grace period has elapsed.
type pendingStarts map[string]<-chan struct{}

func startResources(ctx context.Context, logger *slog.Logger, options clientConfig, w *worker.Worker, waitForDeployment bool) pendingStarts {
	if options.Once {
		return nil
	}
	var keyEnv string
	for _, r := range options.Resources {
		if r.Sync != nil {
			keyEnv = r.Sync.KeyEnv
		}
	}
	pending := pendingStarts{}
	for _, r := range options.Resources {
		if !r.Enabled || r.Start == nil {
			continue
		}
		if r.Sync != nil && waitForDeployment {
			logger.Info("等待首次部署后再启动 ComfyUI", "resource_id", r.ID)
			continue
		}
		if r.Sync != nil && r.Sync.RuntimeSHA256 != "" {
			if _, err := os.Stat(r.Start.Dir); os.IsNotExist(err) {
				logger.Info("等待 Server 分发本机运行时", "resource_id", r.ID)
				continue
			}
		}
		done := make(chan struct{})
		pending[r.ID] = done
		go func() {
			defer close(done)
			startResource(ctx, logger.With("resource_id", r.ID), r, w, keyEnv)
		}()
	}
	return pending
}

// Keep bindings and publications in the heartbeat, but don't trigger discovery
// during cold start: one failed discovery delays the next attempt by 5 minutes.
func (p pendingStarts) snapshot(resources []model.ClientResource) []model.ClientResource {
	if len(p) == 0 {
		return resources
	}
	out := slices.Clone(resources)
	for i, r := range out {
		if done := p[r.ID]; done != nil {
			select {
			case <-done:
				delete(p, r.ID)
			default:
				out[i].Enabled = false
			}
		}
	}
	return out
}

func startResource(ctx context.Context, log *slog.Logger, r resource.Resource, w *worker.Worker, keyEnv string) {
	grace := 2 * time.Minute
	if r.Sync != nil && len(r.Sync.PluginPins) > 0 {
		// A fresh portable install can take nearly two minutes just to
		// import PyTorch and register the custom nodes on Windows.
		grace = 5 * time.Minute
	}
	probe, cancel := context.WithTimeout(ctx, grace)
	defer cancel()
	err := w.Check(probe, r.ID)
	if probe.Err() != nil {
		return
	}
	if err == nil {
		log.Info("复用已就绪的本机资源")
		return
	}
	// Timeouts, TLS and HTTP errors can all mean an existing process is
	// listening. Only a refused connection is grounds to start a new one.
	const wsaConnRefused = syscall.Errno(10061)
	if errors.Is(err, syscall.ECONNREFUSED) || (runtime.GOOS == "windows" && errors.Is(err, wsaConnRefused)) {
		if err := launch(ctx, log, r.Start, keyEnv); err != nil {
			log.Warn("本机资源启动失败，请检查 start_dir 和 start_command", "error", err)
			return
		}
	} else {
		log.Warn("资源健康检查未通过，无法确认端口空闲，跳过启动并等待就绪")
	}
	for {
		select {
		case <-probe.Done():
			if ctx.Err() == nil {
				log.Warn("本机资源等待就绪超时，交由常规健康检查继续探测")
			}
			return
		case <-time.After(2 * time.Second):
			if w.Check(probe, r.ID) == nil {
				log.Info("本机资源已就绪")
				return
			}
		}
	}
}

func launch(ctx context.Context, log *slog.Logger, start *resource.Start, keyEnv string) error {
	// The service can outlive a Client update. Reap it on exit, but never
	// kill it on Client shutdown or forward its output into Client logs.
	cmd := exec.Command(start.Command[0], start.Command[1:]...)
	cmd.Dir = start.Dir
	cmd.Env = slices.DeleteFunc(cmd.Environ(), func(entry string) bool {
		key, _, _ := strings.Cut(entry, "=")
		return strings.HasPrefix(strings.ToUpper(key), "MAHOUJIN_") || (keyEnv != "" && strings.EqualFold(key, keyEnv))
	})
	if err := cmd.Start(); err != nil {
		return err
	}
	log.Info("已启动本机资源，等待就绪", "pid", cmd.Process.Pid)
	go func() {
		if err := cmd.Wait(); err != nil && ctx.Err() == nil {
			log.Warn("本机资源启动进程异常退出", "error", err)
		}
	}()
	return nil
}
