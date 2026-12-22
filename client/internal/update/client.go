// Package update keeps downloads off the heartbeat loop. Only a verified
// download from the configured Server can enter the drain and restart protocol.
package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"time"

	"mahoujin/contracts/release"
)

// Overridden by client-release at build time.
var Version = "0.0.0"

const platform = runtime.GOOS + "-" + runtime.GOARCH
const trialEnv = "MAHOUJIN_UPDATE_TRIAL"

type Client struct {
	status                     release.Status
	log                        *slog.Logger
	root, stage, trial, failed string
	manifest                   release.Manifest
	retryAt                    time.Time
	progress                   atomic.Int64
	downloaded                 chan error
	cancel                     context.CancelFunc
	handoff                    io.WriteCloser
}

func New(once bool, log *slog.Logger) (*Client, error) {
	c := &Client{status: release.Status{Version: Version, Platform: platform, State: "disabled"}, log: log}
	if once {
		return c, nil
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	if filepath.Base(exe) != binary("mahoujin-client") {
		return nil, errors.New("启用自动更新时请保留 mahoujin-client 程序原名")
	}
	c.root = filepath.Dir(exe)
	c.status.State = "idle"
	if trial := os.Getenv(trialEnv); trial != "" {
		if !validStage(trial) {
			return nil, errors.New("无效的更新验证目录")
		}
		c.trial = filepath.Join(c.root, "updates", trial)
		os.Unsetenv(trialEnv)
		c.status.State = "verifying"
	} else if b, err := os.ReadFile(filepath.Join(c.root, "updates", "failed-version")); err == nil && release.Newer(string(b), Version) {
		c.failed = string(b)
		c.status.State = "rolled_back"
		c.status.Target = c.failed
		c.status.Message = "新版本未通过启动验证，已恢复原程序"
	}
	if c.trial == "" {
		cleanupAttempts(c.root, time.Now(), log)
	}
	return c, nil
}

func (c *Client) Status() *release.Status {
	s := c.status
	if s.State == "downloading" {
		s.Progress = int(c.progress.Load())
	}
	return &s
}

func (c *Client) Close() {
	if c.handoff != nil {
		// The helper will not replace anything without this explicit signal.
		_ = json.NewEncoder(c.handoff).Encode(true)
		c.handoff.Close()
		return
	}
	c.reset()
}

func (c *Client) reset() {
	if c.cancel != nil {
		c.cancel()
		c.cancel = nil
	}
	if c.downloaded != nil {
		<-c.downloaded
		c.downloaded = nil
	}
	if c.stage != "" {
		if err := os.RemoveAll(c.stage); err != nil {
			c.log.Warn("清理更新暂存目录失败", "error", err)
		}
		c.stage = ""
	}
	c.manifest = release.Manifest{}
	c.status.State = "idle"
	c.status.Target = ""
	c.status.Message = ""
	c.progress.Store(0)
}

func (c *Client) fail(err error) {
	target := c.status.Target
	c.reset()
	c.status.State = "failed"
	c.status.Target = target
	c.status.Message = "更新失败，1 分钟后重试。请检查本机日志"
	c.retryAt = time.Now().Add(time.Minute)
	c.log.Warn("Client 自动更新失败", "version", target, "error", err)
}

// Advance is called only after an acknowledged heartbeat. In particular a
// locally completed download is never sufficient permission to restart.
func (c *Client) Advance(ctx context.Context, server, token string, m *release.Manifest, ready bool) (bool, error) {
	if c.status.State == "disabled" {
		return false, nil
	}
	if c.trial != "" {
		if !ready {
			return false, nil
		}
		if err := confirmTrial(ctx, c.trial); err != nil {
			return false, err
		}
		c.trial = ""
		cleanupAttempts(c.root, time.Now(), c.log)
		c.status.State = "idle"
		c.log.Info("Client 更新验证成功", "version", Version)
		return false, nil
	}
	if m == nil || !release.Newer(m.Version, Version) {
		if c.status.State != "idle" && c.status.State != "rolled_back" {
			c.reset()
		}
		return false, nil
	}
	if c.failed != "" && !release.Newer(m.Version, c.failed) {
		if c.status.State != "rolled_back" {
			c.reset()
			c.status.State = "rolled_back"
			c.status.Target = c.failed
		}
		return false, nil
	}
	if c.status.State == "failed" && m.Version == c.status.Target && time.Now().Before(c.retryAt) {
		return false, nil
	}
	if *m != c.manifest {
		c.reset()
		c.status.Target = m.Version
		if err := m.Verify(platform, Version); err != nil {
			c.fail(err)
			return false, nil
		}
		if err := c.startDownload(ctx, server, token, *m); err != nil {
			c.fail(err)
		}
		return false, nil
	}
	switch c.status.State {
	case "downloading":
		select {
		case err := <-c.downloaded:
			c.downloaded = nil
			if err != nil {
				c.fail(err)
				return false, nil
			}
			c.cancel()
			c.cancel = nil
			c.status.State = "draining"
			c.log.Info("更新已校验，等待任务结束", "version", m.Version)
		default:
		}
	case "draining":
		if ready {
			if err := c.prepare(ctx); err != nil {
				c.fail(err)
				return false, nil
			}
			c.log.Info("开始更新 Client", "version", m.Version)
			return true, nil
		}
	}
	return false, nil
}

func (c *Client) startDownload(ctx context.Context, server, token string, m release.Manifest) error {
	helper, err := os.Stat(filepath.Join(c.root, binary("updater")))
	if err != nil {
		return err
	}
	if !helper.Mode().IsRegular() {
		return errors.New("updater 无效")
	}
	dir := filepath.Join(c.root, "updates")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("更新目录无效或为链接")
	}
	stage, err := os.MkdirTemp(dir, "attempt-")
	if err != nil {
		return err
	}
	c.stage = stage
	c.manifest = m
	c.status.State = "downloading"
	c.log.Info("下载 Client 更新", "version", m.Version)
	dl, cancel := context.WithTimeout(ctx, 5*time.Minute)
	c.cancel = cancel
	result := make(chan error, 1)
	c.downloaded = result
	go func() { result <- download(dl, server, token, m, filepath.Join(stage, "candidate"), &c.progress) }()
	return nil
}

type progressWriter struct {
	io.Writer
	written, total int64
	progress       *atomic.Int64
}

func (w *progressWriter) Write(p []byte) (int, error) {
	n, err := w.Writer.Write(p)
	w.written += int64(n)
	w.progress.Store(min(100, w.written*100/w.total))
	return n, err
}

func download(ctx context.Context, server, token string, m release.Manifest, path string, progress *atomic.Int64) error {
	url := server + release.DownloadPath + m.Platform + "/" + m.SHA256
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept-Encoding", "identity")
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 || (res.ContentLength >= 0 && res.ContentLength != m.Size) {
		return fmt.Errorf("更新下载响应异常，HTTP %d，长度 %d", res.StatusCode, res.ContentLength)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0700)
	if err != nil {
		return err
	}
	defer f.Close()
	if err = m.CopyVerified(&progressWriter{Writer: f, total: m.Size, progress: progress}, res.Body); err != nil {
		return err
	}
	return f.Sync()
}

// The private pipe carries only locally supplied launch arguments. No command,
// binary path, or download URL is taken from the Server.
func (c *Client) prepare(ctx context.Context) error {
	cmd := exec.Command(filepath.Join(c.root, binary("updater")))
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	input, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	if err = cmd.Start(); err != nil {
		input.Close()
		return err
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	defer func() {
		if c.handoff == nil {
			input.Close()
		}
	}()
	p := plan{Stage: filepath.Base(c.stage), Manifest: c.manifest, Version: Version, Args: os.Args[1:]}
	if err = json.NewEncoder(input).Encode(p); err != nil {
		return err
	}
	timeout := time.NewTimer(10 * time.Second)
	defer timeout.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-exited:
			return fmt.Errorf("updater 提前退出 %v", err)
		case <-timeout.C:
			return errors.New("updater 准备超时")
		case <-time.After(100 * time.Millisecond):
			if _, err := os.Stat(filepath.Join(c.stage, "prepared")); err == nil {
				c.handoff = input
				return nil
			}
		}
	}
}

func validStage(s string) bool {
	return strings.HasPrefix(s, "attempt-") && filepath.Base(s) == s && filepath.IsLocal(s)
}

func binary(name string) string {
	if runtime.GOOS == "windows" {
		return name + ".exe"
	}
	return name
}
