package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"mahoujin/contracts/release"
)

type plan struct {
	Stage    string
	Manifest release.Manifest
	Version  string
	Args     []string
}

// RunHelper runs in a separate executable so Windows can release the old
// image before replacement. The old Client stays available on preflight errors.
func RunHelper() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	root := filepath.Dir(exe)
	dec := json.NewDecoder(os.Stdin)
	var p plan
	if err = dec.Decode(&p); err != nil {
		return err
	}
	if !validStage(p.Stage) {
		return errors.New("无效的更新目录")
	}
	if err = p.Manifest.Verify(platform, p.Version); err != nil {
		return err
	}
	stage := filepath.Join(root, "updates", p.Stage)
	live := filepath.Join(root, binary("mahoujin-client"))
	backup := filepath.Join(stage, "previous")
	next := filepath.Join(stage, "verified")
	// Verify again into a fresh private file just before the handoff.
	if err = copyFile(filepath.Join(stage, "candidate"), next, &p.Manifest); err != nil {
		return err
	}
	// The verified copy is now durable. Release the download before taking
	// the rollback copy, rather than holding three staged binaries at once.
	if err = os.Remove(filepath.Join(stage, "candidate")); err != nil {
		fmt.Fprintln(os.Stderr, "更新下载副本暂未释放，将随暂存目录清理", err)
	}
	if err = copyFile(live, backup, nil); err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(stage, "prepared"), nil, 0600); err != nil {
		return err
	}
	var commit bool
	if err = dec.Decode(&commit); err != nil || !commit {
		return errors.New("原 Client 未确认退出")
	}
	if err = replace(next, live); err == nil {
		if err = trial(live, p); err == nil {
			return nil
		}
		if rollback := replace(backup, live); rollback != nil {
			return fmt.Errorf("还原失败，原程序保存在 %s: %w", backup, rollback)
		}
	}
	fmt.Fprintln(os.Stderr, "更新失败，恢复原 Client", err)
	if e := os.WriteFile(filepath.Join(root, "updates", "failed-version"), []byte(p.Manifest.Version), 0600); e != nil {
		fmt.Fprintln(os.Stderr, "无法记录失败版本", e)
	}
	cmd := exec.Command(live, p.Args...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if e := cmd.Start(); e != nil {
		return fmt.Errorf("恢复后启动失败: %w", e)
	}
	os.RemoveAll(stage)
	return cmd.Process.Release()
}

func copyFile(src, dst string, m *release.Manifest) error {
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	defer f.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0700)
	if err != nil {
		return err
	}
	defer out.Close()
	if m != nil {
		err = m.CopyVerified(out, f)
	} else {
		_, err = io.Copy(out, f)
	}
	if err != nil {
		return err
	}
	return out.Sync()
}

func replace(src, dst string) error {
	deadline := time.Now().Add(10 * time.Second)
	for {
		err := os.Rename(src, dst)
		if err == nil || time.Now().After(deadline) {
			return err
		}
		time.Sleep(150 * time.Millisecond)
	}
}

func trial(live string, p plan) error {
	stage := filepath.Join(filepath.Dir(live), "updates", p.Stage)
	cmd := exec.Command(live, p.Args...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	cmd.Env = append(os.Environ(), trialEnv+"="+p.Stage)
	if err := cmd.Start(); err != nil {
		return err
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	runningTrial := true
	defer func() {
		if runningTrial {
			_ = cmd.Process.Kill()
			<-exited
		}
	}()
	timeout := time.NewTimer(45 * time.Second)
	defer timeout.Stop()
	for {
		select {
		case err := <-exited:
			runningTrial = false // already reaped
			return fmt.Errorf("新版 Client 提前退出 %v", err)
		case <-timeout.C:
			return errors.New("新版 Client 未在 45 秒内完成首个心跳")
		case <-time.After(100 * time.Millisecond):
			b, err := os.ReadFile(filepath.Join(stage, "ready"))
			if err != nil || len(b) == 0 {
				continue
			}
			if string(b) != p.Manifest.Version {
				return errors.New("实际启动版本与清单不符")
			}
			if err = os.WriteFile(filepath.Join(stage, "accepted"), nil, 0600); err != nil {
				return err
			}
			runningTrial = false
			return nil
		}
	}
}

// The candidate continues reporting disabled resources until the helper
// commits. No job can start while a startup rollback is still possible.
func confirmTrial(ctx context.Context, stage string) error {
	if err := os.WriteFile(filepath.Join(stage, "ready"), []byte(Version), 0600); err != nil {
		return err
	}
	timeout := time.NewTimer(10 * time.Second)
	defer timeout.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timeout.C:
			return errors.New("未收到 updater 确认")
		case <-time.After(100 * time.Millisecond):
			if _, err := os.Stat(filepath.Join(stage, "accepted")); err == nil {
				os.RemoveAll(stage)
				return nil
			}
		}
	}
}
