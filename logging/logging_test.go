package logging

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"strings"
	"sync"
	"testing"
)

const job = "job_0123456789abcdef0123456789abcdef"

func TestConsoleAndJSON(t *testing.T) {
	for _, format := range []string{"console", "json"} {
		t.Run(format, func(t *testing.T) {
			var buf bytes.Buffer
			l, err := (Options{Format: format}).newLogger(&buf, "Server", false, []string{"secret-value"})
			if err != nil {
				t.Fatal(err)
			}
			l.Debug("hidden")
			l.With("job_id", job).Info("任务完成", "elapsed_ms", 36, "artifacts", 2)
			l.Warn("安全测试", "input", "private-input", "client_token", "private-key", "error", errors.New("secret-value\r\n\x1b[31mBearer other-key {\"text\":\"private-text\"}"))
			raw := buf.String()
			for _, v := range []string{"hidden", "private-", "other-key", "secret-value", "\r", "\x1b"} {
				if strings.Contains(raw, v) {
					t.Fatalf("unexpected %q: %s", v, raw)
				}
			}
			lines := strings.Split(strings.TrimSpace(raw), "\n")
			if len(lines) != 2 {
				t.Fatal(raw)
			}
			if format == "console" {
				if !strings.Contains(lines[0], job[:16]) || strings.Contains(lines[0], job) || !strings.Contains(lines[0], "用时 36ms") {
					t.Fatal(raw)
				}
			} else {
				var row map[string]any
				if json.Unmarshal([]byte(lines[0]), &row) != nil || row["component"] != "Server" || row["level"] != "INFO" || row["job_id"] != job || row["elapsed_ms"] != float64(36) || row["artifacts"] != float64(2) {
					t.Fatal(raw)
				}
			}
		})
	}
}
func TestConcurrentConsoleWrites(t *testing.T) {
	var buf bytes.Buffer
	l, err := (Options{Level: "debug"}).newLogger(&buf, "Client", true, nil)
	if err != nil {
		t.Fatal(err)
	}
	l = l.With("job_id", job)
	var group sync.WaitGroup
	for i := range 100 {
		group.Add(1)
		go func() { defer group.Done(); l.WithGroup("worker").Debug("请求", "index", i) }()
	}
	group.Wait()
	raw := buf.String()
	if strings.Count(raw, "\n") != 100 || strings.Count(raw, job) != 100 || !strings.Contains(raw, "\x1b[") {
		t.Fatal("interleaved log records")
	}
	for i := range 100 {
		if !strings.Contains(raw, fmt.Sprintf("worker.index %d\n", i)) {
			t.Fatal(i)
		}
	}
}
func TestLogOptions(t *testing.T) {
	t.Setenv("MAHOUJIN_LOG_FORMAT", "json")
	t.Setenv("MAHOUJIN_LOG_LEVEL", "debug")
	flags := flag.NewFlagSet("test", flag.ContinueOnError)
	opts := Bind(flags, "console", "info")
	if err := flags.Parse([]string{"--log-level=warn"}); err != nil {
		t.Fatal(err)
	}
	if opts.Format != "json" || opts.Level != "warn" {
		t.Fatal(opts)
	}
	for _, o := range []Options{{Level: "invalid"}, {Format: "invalid"}} {
		if _, err := o.Logger("Client"); err == nil {
			t.Fatal(o)
		}
	}
}
