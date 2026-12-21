// Package logging provides the same console layout and JSON fields to both binaries.
package logging

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
)

type Options struct{ Format, Level string }

// Bind applies file < environment < command line precedence.
func Bind(f *flag.FlagSet, format, level string) *Options {
	o := new(Options)
	fallback := func(name, value, def string) string {
		if env := strings.TrimSpace(os.Getenv(name)); env != "" {
			return env
		}
		if value != "" {
			return value
		}
		return def
	}
	f.StringVar(&o.Format, "log-format", fallback("MAHOUJIN_LOG_FORMAT", format, "console"), "日志格式 console 或 json")
	f.StringVar(&o.Level, "log-level", fallback("MAHOUJIN_LOG_LEVEL", level, "info"), "日志级别 debug、info、warn 或 error")
	return o
}

func (o Options) Logger(component string, secrets ...string) (*slog.Logger, error) {
	info, err := os.Stdout.Stat()
	terminal := err == nil && info.Mode()&os.ModeCharDevice != 0
	_, noColor := os.LookupEnv("NO_COLOR")
	return o.newLogger(os.Stdout, component, terminal && !noColor && os.Getenv("TERM") != "dumb", secrets)
}

func (o Options) newLogger(w io.Writer, component string, color bool, secrets []string) (*slog.Logger, error) {
	var level slog.Level
	switch strings.ToLower(strings.TrimSpace(o.Level)) {
	case "debug":
		level = slog.LevelDebug
	case "", "info":
		level = slog.LevelInfo
	case "warn":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	default:
		return nil, fmt.Errorf("无效的 log-level %q，可选 debug、info、warn、error", o.Level)
	}
	scrub := sanitizer(secrets)
	switch strings.ToLower(strings.TrimSpace(o.Format)) {
	case "json":
		handler := slog.NewJSONHandler(w, &slog.HandlerOptions{Level: level, ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr { return scrub.attr(a) }})
		return slog.New(handler).With("component", component), nil
	case "", "console":
		return slog.New(&console{sink: &sink{out: w}, level: level, component: component, color: color, scrub: scrub}), nil
	default:
		return nil, fmt.Errorf("无效的 log-format %q，可选 console、json", o.Format)
	}
}

// Keep request bodies and credentials out of both outputs. Bound error detail
// and neutralize terminal controls even if a peer sends multi-line text.
type sanitizer []string

var bearer = regexp.MustCompile(`(?i)bearer[ \t]+[^ \t\r\n",;]+`)

func (s sanitizer) text(value string) string {
	for _, secret := range s {
		if secret != "" && (len(secret) >= 6 || value == secret) {
			value = strings.ReplaceAll(value, secret, "[redacted]")
		}
	}
	value = bearer.ReplaceAllString(value, "Bearer [redacted]")
	value = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			return ' '
		}
		return r
	}, value)
	if len(value) > 512 {
		chars := []rune(value)
		if len(chars) > 512 {
			return string(chars[:512]) + "…"
		}
	}
	return value
}
func (s sanitizer) attr(a slog.Attr) slog.Attr {
	k := strings.ToLower(a.Key)
	switch k {
	case "authorization", "password", "secret", "api_key", "input", "prompt", "workflow", "config", "token":
		return slog.String(a.Key, "[redacted]")
	}
	if strings.HasSuffix(k, "_token") || strings.HasSuffix(k, "_key") {
		return slog.String(a.Key, "[redacted]")
	}
	if a.Value.Kind() == slog.KindString || a.Value.Kind() == slog.KindAny && k != slog.LevelKey {
		value := a.Value.String()
		// Some upstream errors embed entire JSON documents or HTML error pages.
		if k == "error" || k == "warning" || k == "panic" || k == "message" {
			for _, secret := range s {
				if secret != "" && len(secret) < 6 {
					value = strings.ReplaceAll(value, secret, "[redacted]")
				}
			}
			for _, start := range []string{"{", "[\"", "<html", "<!DOCTYPE"} {
				if i := strings.Index(value, start); i >= 0 {
					value = value[:i] + "[已省略响应正文]"
				}
			}
		}
		return slog.String(a.Key, s.text(value))
	}
	return a
}

type sink struct {
	mu  sync.Mutex
	out io.Writer
}
type console struct {
	sink      *sink
	component string
	level     slog.Level
	color     bool
	scrub     sanitizer
	prefix    string
	fields    []string
}

func (h *console) Enabled(_ context.Context, l slog.Level) bool { return l >= h.level }
func (h *console) WithAttrs(attrs []slog.Attr) slog.Handler {
	c := *h
	c.fields = slices.Clone(h.fields)
	for _, a := range attrs {
		c.fields = c.appendField(c.fields, c.prefix, a)
	}
	return &c
}
func (h *console) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	c := *h
	c.prefix += name + "."
	return &c
}

var labels = map[string]string{
	"url": "", "server": "Server", "address": "监听", "listen": "监听", "worker_url": "执行地址", "data_dir": "数据", "web_dir": "前端",
	"client_id": "客户端", "host_id": "主机", "resource_id": "资源", "node_id": "节点", "provider": "驱动", "pipeline": "管线", "kind": "类型", "kinds": "类型",
	"pipelines": "管线", "resources": "资源数", "capacity": "并发", "attempt": "尝试", "worker": "执行端", "interval": "心跳",
	"job_id": "", "remote_id": "上游任务", "artifacts": "产物", "elapsed_ms": "用时", "queue_ms": "排队", "retry": "重试间隔",
	"workflows": "工作流", "imported": "新增", "updated": "更新", "existing": "已有", "count": "数量", "name": "名称",
	"gpu": "", "system": "", "hint": "", "message": "", "warning": "", "error": "原因", "code": "分类", "op": "操作",
}

func (h *console) appendField(fields []string, prefix string, a slog.Attr) []string {
	a.Value = a.Value.Resolve()
	if a.Equal(slog.Attr{}) {
		return fields
	}
	if a.Value.Kind() == slog.KindGroup {
		if a.Key != "" {
			prefix += a.Key + "."
		}
		for _, sub := range a.Value.Group() {
			fields = h.appendField(fields, prefix, sub)
		}
		return fields
	}
	a = h.scrub.attr(a)
	value := a.Value.String()
	if value == "" {
		return fields
	}
	if a.Key == "job_id" && h.level > slog.LevelDebug && strings.HasPrefix(value, "job_") && len(value) == 36 {
		value = value[:16]
	}
	if a.Value.Kind() == slog.KindInt64 && strings.HasSuffix(a.Key, "_ms") {
		value = (time.Duration(a.Value.Int64()) * time.Millisecond).String()
		if a.Value.Int64() == 0 {
			value = "<1ms"
		}
	}
	if a.Key == "attempt" && value == "1" && h.level > slog.LevelDebug {
		return fields
	}
	if a.Value.Kind() == slog.KindBool {
		switch a.Key {
		case "auto_pipelines":
			if !a.Value.Bool() {
				return fields
			}
			return append(fields, "自动发现")
		case "enabled":
			if a.Value.Bool() {
				return fields
			}
			return append(fields, "已停用")
		case "auth_enabled":
			if a.Value.Bool() {
				return append(fields, "已启用鉴权")
			}
			return append(fields, "未启用鉴权")
		}
	}
	label, ok := labels[prefix+a.Key]
	if !ok {
		label = prefix + a.Key
	}
	if label != "" {
		value = label + " " + value
	}
	return append(fields, value)
}
func (h *console) Handle(_ context.Context, r slog.Record) error {
	fields := slices.Clip(h.fields)
	r.Attrs(func(a slog.Attr) bool { fields = h.appendField(fields, h.prefix, a); return true })
	stamp := r.Time.Format("01-02 15:04:05.000")
	level := fmt.Sprintf("%-5s", r.Level)
	sep := " · "
	if h.color {
		c := "36"
		switch {
		case r.Level >= slog.LevelError:
			c = "31"
		case r.Level >= slog.LevelWarn:
			c = "33"
		case r.Level < slog.LevelInfo:
			c = "90"
		}
		stamp = "\x1b[90m" + stamp + "\x1b[0m"
		level = "\x1b[" + c + "m" + level + "\x1b[0m"
		sep = " \x1b[90m·\x1b[0m "
	}
	line := stamp + "  " + level + "  " + h.component + "  " + h.scrub.text(r.Message)
	if len(fields) > 0 {
		line += sep + strings.Join(fields, sep)
	}
	h.sink.mu.Lock()
	defer h.sink.mu.Unlock()
	_, err := io.WriteString(h.sink.out, line+"\n")
	return err
}
