package main

import (
	"context"
	"crypto/rand"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"mahoujin/client/internal/config"
	"mahoujin/client/internal/heartbeat"
	"mahoujin/client/internal/metrics"
	"mahoujin/client/internal/peer"
	"mahoujin/client/internal/resource"
	"mahoujin/client/internal/transport"
	"mahoujin/client/internal/update"
	"mahoujin/client/worker"
	"mahoujin/contracts/bundle"
	"mahoujin/contracts/model"
	"mahoujin/logging"
)

const (
	defaultConfigName        = "mahoujin-client.toml"
	heartbeatStatusInterval  = 5 * time.Minute
	heartbeatFailureReminder = 5 * time.Minute
)

type clientConfig struct {
	UpdateKey    string
	logs         logging.Options
	ServerURL    string
	ClientID     string
	HostID       string
	Token        string
	NvidiaSMI    string
	Listen       string
	AdvertiseURL string
	Interval     time.Duration
	Once         bool
	Policy       *config.Client
	Resources    []resource.Resource
}

var clientNamePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$`)

func main() {
	if len(os.Args) == 2 && os.Args[1] == "--version" {
		fmt.Println(update.Version)
		return
	}
	if handled, err := runClientSubcommand(os.Args[1:]); handled {
		if errors.Is(err, flag.ErrHelp) {
			return
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	config, err := parseClientConfig(os.Args[1:])
	if errors.Is(err, flag.ErrHelp) {
		return
	}
	logger, logErr := config.logs.Logger("Client", config.Token)
	if logErr != nil {
		fmt.Fprintln(os.Stderr, logErr)
		os.Exit(1)
	}
	slog.SetDefault(logger)
	if err == nil {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		err = runClient(ctx, logger, config)
	}
	if err != nil {
		logger.Error("客户端异常退出", "error", err)
		os.Exit(1)
	}
}

func parseClientConfig(arguments []string) (clientConfig, error) {
	hostname, _ := os.Hostname()
	file, err := loadConfigFile(configPath(arguments))
	if err != nil {
		return clientConfig{}, err
	}
	policy, err := file.Policy()
	if err != nil {
		return clientConfig{}, err
	}
	fileInterval, err := file.Duration()
	if err != nil {
		return clientConfig{}, err
	}
	defaultInterval := 5 * time.Second
	if fileInterval > 0 {
		defaultInterval = fileInterval
	}
	defaultServer := firstNonEmpty(os.Getenv("MAHOUJIN_SERVER_URL"), file.ServerURL)
	defaultClientID := firstNonEmpty(os.Getenv("MAHOUJIN_CLIENT_ID"), file.ClientID, hostname)
	defaultHostID := firstNonEmpty(os.Getenv("MAHOUJIN_CLIENT_HOST_ID"), file.HostID, hostname)
	defaultToken := firstNonEmpty(os.Getenv("MAHOUJIN_CLIENT_TOKEN"), file.Token)
	defaultNvidiaSMI := firstNonEmpty(os.Getenv("MAHOUJIN_NVIDIA_SMI"), file.NvidiaSMI, "nvidia-smi")
	defaultListen := firstNonEmpty(os.Getenv("MAHOUJIN_CLIENT_LISTEN"), file.Listen, "0.0.0.0:9100")
	defaultAdvertise := firstNonEmpty(os.Getenv("MAHOUJIN_CLIENT_ADVERTISE_URL"), file.AdvertiseURL)

	flags := flag.NewFlagSet("mahoujin-client", flag.ContinueOnError)
	flags.Usage = func() {
		fmt.Fprintf(flags.Output(), "用法：mahoujin-client [选项]\n")
		fmt.Fprintf(flags.Output(), "      mahoujin-client init-config [--force] <配置文件路径或目录>\n\n")
		flags.PrintDefaults()
	}
	flags.String("config", "", "客户端 TOML 配置文件路径（默认读取当前目录或程序目录的 "+defaultConfigName+"）")
	server := flags.String("server", defaultServer, "Mahoujin Server HTTP(S) 地址")
	clientID := flags.String("client-id", defaultClientID, "客户端唯一标识")
	hostID := flags.String("host-id", defaultHostID, "物理主机 hostId")
	token := flags.String("token", defaultToken, "client token（server 与 worker 共用）")
	nvidiaSMI := flags.String("nvidia-smi", defaultNvidiaSMI, "nvidia-smi 可执行文件路径")
	listen := flags.String("listen", defaultListen, "worker 监听地址，例如 0.0.0.0:9100")
	advertise := flags.String("advertise-url", defaultAdvertise, "Server 访问本机执行服务的地址；留空时按 listen 与 Server 地址推断")
	interval := flags.Duration("interval", defaultInterval, "心跳间隔，范围 2s-10s")
	once := flags.Bool("once", false, "只采集并上报一次")
	// Never print tokens from the configuration or environment in --help.
	flags.Lookup("token").DefValue = ""
	logs := logging.Bind(flags, file.LogFormat, file.LogLevel)
	if err := flags.Parse(arguments); err != nil {
		return clientConfig{}, err
	}
	if flags.NArg() != 0 {
		return clientConfig{}, fmt.Errorf("无法识别的位置参数：%s", strings.Join(flags.Args(), " "))
	}

	parsedURL, err := url.Parse(strings.TrimSpace(*server))
	if err != nil || parsedURL.Host == "" || (parsedURL.Scheme != "http" && parsedURL.Scheme != "https") || parsedURL.User != nil || parsedURL.RawQuery != "" || parsedURL.Fragment != "" {
		return clientConfig{}, fmt.Errorf("--server 必须是有效的 HTTP(S) 地址")
	}
	if !clientNamePattern.MatchString(*clientID) || !clientNamePattern.MatchString(*hostID) {
		return clientConfig{}, fmt.Errorf("client-id 和 host-id 需为 1-64 位字母、数字、点、下划线或连字符")
	}
	if strings.TrimSpace(*token) == "" {
		return clientConfig{}, fmt.Errorf("必须通过 --token、MAHOUJIN_CLIENT_TOKEN 或配置文件配置 client token")
	}
	if *interval < 2*time.Second || *interval > 10*time.Second {
		return clientConfig{}, fmt.Errorf("心跳间隔必须在 2s-10s 之间")
	}
	if strings.TrimSpace(*nvidiaSMI) == "" {
		return clientConfig{}, fmt.Errorf("nvidia-smi 路径不能为空")
	}
	listenValue, err := normalizeListen(*listen)
	if err != nil {
		return clientConfig{}, err
	}
	serverURL := strings.TrimRight(parsedURL.String(), "/")
	advertiseValue := ""
	if policy != nil && !*once {
		key := strings.TrimSpace(os.Getenv(policy.KeyEnv))
		if len(key) < 32 || key == strings.TrimSpace(*token) {
			return clientConfig{}, errors.New("Client 需要独立的至少 32 字节同步密钥环境变量")
		}
		advertiseValue = strings.TrimSpace(*advertise)
		if advertiseValue == "" {
			advertiseValue, err = detectAdvertiseURL(serverURL, listenValue)
			if err != nil {
				return clientConfig{}, err
			}
		}
		advertiseValue, err = config.NormalizeURL(advertiseValue)
		if err != nil {
			return clientConfig{}, fmt.Errorf("--advertise-url 无效: %w", err)
		}
		parsedAdvertise, err := url.Parse(advertiseValue)
		if err != nil || parsedAdvertise.Path != "" {
			return clientConfig{}, fmt.Errorf("--advertise-url 必须是 worker 根地址，不能包含路径")
		}
	}
	return clientConfig{
		logs: *logs, UpdateKey: strings.TrimSpace(file.UpdatePublicKey),
		ServerURL: serverURL, ClientID: *clientID, HostID: *hostID, Token: strings.TrimSpace(*token),
		NvidiaSMI: *nvidiaSMI, Listen: listenValue, AdvertiseURL: advertiseValue,
		Interval: *interval, Once: *once, Policy: policy,
	}, nil
}

// configPath resolves the configuration file. An explicit --config or
// MAHOUJIN_CLIENT_CONFIG must exist; the implicit default file is optional.
func configPath(arguments []string) string {
	explicit := ""
	for index, argument := range arguments {
		switch {
		case argument == "--config" || argument == "-config":
			if index+1 < len(arguments) {
				explicit = arguments[index+1]
			}
		case strings.HasPrefix(argument, "--config="):
			explicit = strings.TrimPrefix(argument, "--config=")
		case strings.HasPrefix(argument, "-config="):
			explicit = strings.TrimPrefix(argument, "-config=")
		}
	}
	if strings.TrimSpace(explicit) != "" {
		return "required:" + strings.TrimSpace(explicit)
	}
	if environment := strings.TrimSpace(os.Getenv("MAHOUJIN_CLIENT_CONFIG")); environment != "" {
		return "required:" + environment
	}
	executable, _ := os.Executable()
	executableDir := ""
	if executable != "" {
		executableDir = filepath.Dir(executable)
	}
	for _, directory := range []string{"", executableDir} {
		candidate := filepath.Join(directory, defaultConfigName)
		if info, err := os.Stat(candidate); err == nil && info.Mode().IsRegular() {
			return candidate
		}
	}
	return ""
}

func loadConfigFile(path string) (config.File, error) {
	required := strings.HasPrefix(path, "required:")
	path = strings.TrimPrefix(path, "required:")
	if path == "" {
		return config.File{}, nil
	}
	file, err := config.Load(path)
	if os.IsNotExist(err) && !required {
		return config.File{}, nil
	}
	return file, err
}

func normalizeListen(value string) (string, error) {
	value = strings.TrimSpace(value)
	host, port, err := net.SplitHostPort(value)
	if err != nil {
		return "", fmt.Errorf("--listen 必须是 host:port：%w", err)
	}
	parsedPort, err := strconv.Atoi(port)
	if err != nil || parsedPort < 1 || parsedPort > 65535 {
		return "", fmt.Errorf("--listen 端口必须在 1-65535 之间")
	}
	return net.JoinHostPort(host, port), nil
}

func detectAdvertiseURL(serverURL, listen string) (string, error) {
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return "", err
	}
	if ip := net.ParseIP(strings.Trim(host, "[]")); host != "" && (ip == nil || !ip.IsUnspecified()) {
		return "http://" + net.JoinHostPort(host, port), nil
	}
	server, err := url.Parse(serverURL)
	if err != nil {
		return "", err
	}
	serverAddress := server.Host
	if server.Port() == "" {
		if server.Scheme == "https" {
			serverAddress = net.JoinHostPort(server.Hostname(), "443")
		} else {
			serverAddress = net.JoinHostPort(server.Hostname(), "80")
		}
	}
	connection, err := net.DialTimeout("udp", serverAddress, 3*time.Second)
	if err != nil {
		return "", fmt.Errorf("无法推断本机对外地址，请设置 --advertise-url：%w", err)
	}
	defer connection.Close()
	address, ok := connection.LocalAddr().(*net.UDPAddr)
	if !ok || address.IP == nil || address.IP.IsUnspecified() {
		return "", fmt.Errorf("无法推断本机对外地址，请设置 --advertise-url")
	}
	return "http://" + net.JoinHostPort(address.IP.String(), port), nil
}

func joinKinds(kinds []model.PipelineKind) string {
	names := make([]string, len(kinds))
	for i, k := range kinds {
		names[i] = string(k)
	}
	return strings.Join(names, ", ")
}

var errReconfigure = errors.New("Server 已更新资源配置")

func runClient(ctx context.Context, logger *slog.Logger, options clientConfig) error {
	// A session owns one immutable profile. Tear down its HTTP listener and
	// transfers before binding a replacement. No local definitions are loaded.
	for ctx.Err() == nil {
		err := runSession(ctx, logger, &options)
		if !errors.Is(err, errReconfigure) {
			return err
		}
	}
	return nil
}

func runSession(ctx context.Context, logger *slog.Logger, options *clientConfig) error {
	updater, err := update.New(options.UpdateKey, options.Once, logger)
	if err != nil {
		return err
	}
	// Finish the handoff only after the local HTTP server has shut down.
	defer updater.Close()
	peerCtx, stopPeer := context.WithCancel(ctx)
	syncer, err := peer.New(peerCtx, options.ClientID, options.Token, options.Resources, logger)
	if err != nil {
		stopPeer()
		return err
	}
	if syncer != nil {
		defer syncer.Close()
		options.Resources = syncer.Resources()
	}
	defer stopPeer()
	var active atomic.Pointer[worker.Worker]
	var advertised []model.ClientResource
	var pending pendingStarts
	if len(options.Resources) == 0 {
		logger.Info("上报主机状态，等待 Server 配置", "client_id", options.ClientID, "server", options.ServerURL)
	} else {
		handler, err := worker.New(options.ClientID, options.HostID, options.Token, options.Resources)
		if err != nil {
			return err
		}
		advertised = handler.Resources()
		listener, err := net.Listen("tcp", options.Listen)
		if err != nil {
			return fmt.Errorf("worker 监听 %s 失败：%w", options.Listen, err)
		}
		active.Store(handler)
		if !options.Once {
			syncer.CheckRestored(peerCtx)
		}
		router := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if syncer != nil && strings.HasPrefix(r.URL.Path, bundle.Prefix) {
				syncer.ServeHTTP(w, r)
				return
			}
			active.Load().ServeHTTP(w, r)
		})
		server := &http.Server{Handler: router, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 120 * time.Second}
		go func() {
			if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
				logger.Error("执行服务异常停止", "error", err)
			}
		}()
		defer func() {
			shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_ = server.Shutdown(shutdown)
		}()
		logger.Info("执行服务已启动", "client_id", options.ClientID, "server", options.ServerURL, "worker_url", options.AdvertiseURL)
		warnUnreachableAdvertise(logger, *options)
		startupCtx, stopStartup := context.WithCancel(ctx)
		defer stopStartup()
		pending = startResources(startupCtx, logger, *options, handler, syncer.WaitForDeployment())
		for _, r := range options.Resources {
			if r.Sync == nil || !r.Enabled {
				continue
			}
			started := pending[r.ID]
			syncer.ConfigureServer(options.ServerURL, func(ctx context.Context) error {
				// Wait for a pre-existing local launch before probing again.
				if started != nil {
					select {
					case <-started:
					case <-ctx.Done():
						return ctx.Err()
					}
				}
				if ctx.Err() != nil {
					return ctx.Err()
				}
				startResource(ctx, logger.With("resource_id", r.ID), r, handler, r.Sync.KeyEnv)
				return handler.Check(ctx, r.ID)
			})
		}
	}
	logger.Debug("运行配置", "host_id", options.HostID, "listen", options.Listen, "interval", options.Interval)
	for _, r := range advertised {
		fields := []any{"resource_id", r.ID, "provider", r.Provider, "kinds", joinKinds(r.Capability.Kinds), "enabled", r.Enabled}
		if r.Capability.Target == "slots" {
			fields = append(fields, "capacity", r.Capacity)
		}
		if len(r.Publications) > 0 {
			var names []string
			for _, p := range r.Publications {
				names = append(names, p.Name)
			}
			fields = append(fields, "pipelines", strings.Join(names, ", "))
		}
		logger.Info("资源配置", fields...)
		if r.Enabled && len(r.Publications) == 0 {
			logger.Info("等待 Server 分配管线", "resource_id", r.ID)
		}
	}
	httpClient := &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	// 先取一次基线，下一次心跳就能算出 CPU 使用率。
	_, _ = metrics.CollectSystem()
	ticker := time.NewTicker(options.Interval)
	defer ticker.Stop()
	lastWarnings := ""
	lastGPUError := ""
	lastSystemError := ""
	lastHeartbeatError := ""
	var key []byte
	if options.Policy != nil {
		key = []byte(os.Getenv(options.Policy.KeyEnv))
	}
	var lastStatusLog time.Time
	var lastFailureLog time.Time
	for {
		collectContext, cancel := context.WithTimeout(ctx, 5*time.Second)
		gpus, gpuErr := metrics.CollectNVIDIA(collectContext, options.NvidiaSMI)
		cancel()
		if ctx.Err() != nil {
			return nil
		}
		if gpuErr != nil {
			if gpuErr.Error() != lastGPUError {
				level := slog.LevelDebug
				for _, r := range advertised {
					if r.Enabled && r.Capability.Target == "host" {
						level = slog.LevelWarn
						break
					}
				}
				logger.Log(ctx, level, "GPU 指标不可用", "error", gpuErr)
				lastGPUError = gpuErr.Error()
			}
			gpus = []heartbeat.GPUMetrics{}
		} else {
			if lastGPUError != "" {
				logger.Info("GPU 指标已恢复")
			}
			lastGPUError = ""
		}
		var systemMetrics *heartbeat.SystemMetrics
		if collected, systemErr := metrics.CollectSystem(); systemErr != nil {
			if systemErr.Error() != lastSystemError {
				logger.Warn("系统指标不可用", "error", systemErr)
				lastSystemError = systemErr.Error()
			}
		} else {
			if lastSystemError != "" {
				logger.Info("系统指标已恢复")
			}
			lastSystemError = ""
			systemMetrics = &collected
		}
		payload := heartbeat.Payload{
			ClientID: options.ClientID, HostID: options.HostID, WorkerURL: options.AdvertiseURL,
			System: systemMetrics, GPUs: gpus, Software: updater.Status(),
		}
		if !options.Once && options.Policy != nil {
			var challenge [32]byte
			rand.Read(challenge[:])
			payload.Hello = fmt.Sprintf("%x", challenge)
			if syncer != nil {
				payload.Sync = syncer.Status()
				slot := syncer.Advertise(pending.snapshot(advertised))[0]
				payload.Sync.Binding = slot.Binding
				payload.Sync.Ready = slot.Enabled
			}
			payload.Proof = bundle.ReportProof(key, payload.ClientID, payload.HostID, payload.WorkerURL, payload.Hello, payload.Sync)
		}
		result, heartbeatErr := transport.PostHeartbeat(ctx, httpClient, options.ServerURL, options.Token, payload)
		if heartbeatErr == nil && payload.Hello != "" {
			switch {
			case syncer == nil && result.Bootstrap != nil:
				res, err := options.Policy.Resource(*result.Bootstrap, options.ClientID, payload.Hello)
				if err != nil {
					heartbeatErr = err
					break
				}
				options.Resources = []resource.Resource{res}
				return errReconfigure
			case syncer != nil && (result.Sync == nil || !result.Sync.Verify(key, options.ClientID, payload.Hello, options.Policy.TrustedKey)):
				heartbeatErr = errors.New("Server 目录未配置或控制响应签名无效")
			case syncer != nil && result.Sync.Reconfigure:
				options.Resources = nil
				return errReconfigure
			}
		}
		now := time.Now()
		if ctx.Err() != nil {
			return nil
		}
		if heartbeatErr != nil {
			syncer.Disconnected()
			if options.Once {
				return fmt.Errorf("心跳失败: %w", heartbeatErr)
			}
			if heartbeatErr.Error() != lastHeartbeatError || now.Sub(lastFailureLog) >= heartbeatFailureReminder {
				logger.Error("心跳上报失败", "server", options.ServerURL,
					"error", heartbeatErr, "retry", options.Interval)
				lastHeartbeatError = heartbeatErr.Error()
				lastFailureLog = now
			}
			lastStatusLog = time.Time{}
		} else {
			if lastStatusLog.IsZero() || now.Sub(lastStatusLog) >= heartbeatStatusInterval {
				message := "心跳正常"
				if lastHeartbeatError != "" {
					message = "心跳恢复"
				} else if lastStatusLog.IsZero() {
					message = "已连接 Server"
				}
				fields := []any{"resources", len(advertised)}
				if len(gpus) > 0 {
					fields = append(fields, "gpu", formatGPUStatus(gpus))
				}
				if systemMetrics != nil {
					fields = append(fields, "system", formatSystemStatus(systemMetrics))
				}
				logger.Info(message, fields...)
				lastHeartbeatError = ""
				lastFailureLog = time.Time{}
				lastStatusLog = now
			}
			lastWarnings = logWarnings(logger, result.Warnings, lastWarnings)
			if !options.Once {
				if next := syncer.Advance(peerCtx, result.Sync, options.HostID, options.Token); next != nil {
					active.Store(next)
					advertised = next.Resources()
				}
				restart, err := updater.Advance(ctx, options.ServerURL, options.Token, result.Update, result.RestartReady)
				if err != nil {
					return err
				}
				if restart {
					return nil
				}
			}
		}
		if options.Once {
			return heartbeatErr
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

func logWarnings(logger *slog.Logger, warnings []string, previous string) string {
	joined := strings.Join(warnings, "\n")
	if joined == previous {
		return previous
	}
	for _, warning := range warnings {
		logger.Warn("Server 提示", "message", warning)
	}
	if len(warnings) == 0 && previous != "" {
		logger.Info("Server 提示已清除")
	}
	return joined
}

func formatGPUStatus(gpus []heartbeat.GPUMetrics) string {
	if len(gpus) == 0 {
		return "未采集到 GPU"
	}
	parts := make([]string, 0, len(gpus))
	for _, gpu := range gpus {
		utilization := "—"
		if gpu.Utilization != nil {
			utilization = fmt.Sprintf("%.0f%%", *gpu.Utilization)
		}
		temperature := ""
		if gpu.Temperature != nil {
			temperature = fmt.Sprintf(" %.0f°C", *gpu.Temperature)
		}
		parts = append(parts, fmt.Sprintf("GPU %d %s %s/%s%s", gpu.Index, utilization,
			formatBytes(gpu.MemoryUsed), formatBytes(gpu.MemoryTotal), temperature))
	}
	return strings.Join(parts, " · ")
}

func formatSystemStatus(system *heartbeat.SystemMetrics) string {
	if system == nil || system.MemoryTotal == 0 {
		return "未采集到 CPU/内存"
	}
	cpu := "—"
	if system.CPUUtilization != nil {
		cpu = fmt.Sprintf("%.0f%%", *system.CPUUtilization)
	}
	return fmt.Sprintf("CPU %s · 内存 %s/%s", cpu, formatBytes(system.MemoryUsed), formatBytes(system.MemoryTotal))
}

func formatBytes(value int64) string {
	if value < 1024 {
		return fmt.Sprintf("%d B", value)
	}
	units := []string{"KB", "MB", "GB", "TB"}
	size := float64(value)
	unit := "B"
	for _, next := range units {
		size /= 1024
		unit = next
		if size < 1024 {
			break
		}
	}
	return fmt.Sprintf("%.1f %s", size, unit)
}

func warnUnreachableAdvertise(logger *slog.Logger, options clientConfig) {
	advertise, err := url.Parse(options.AdvertiseURL)
	if err != nil {
		return
	}
	advertiseIP := net.ParseIP(advertise.Hostname())
	server, err := url.Parse(options.ServerURL)
	if err != nil {
		return
	}
	serverIP := net.ParseIP(server.Hostname())
	serverLoopback := strings.EqualFold(server.Hostname(), "localhost") || (serverIP != nil && serverIP.IsLoopback())
	if advertiseIP != nil && advertiseIP.IsLoopback() && !serverLoopback {
		logger.Warn("worker 只监听回环地址，Server 可能无法访问；请设置 --advertise-url 或修改 --listen",
			"worker_url", options.AdvertiseURL)
		return
	}
	bindHost, _, err := net.SplitHostPort(options.Listen)
	if err != nil {
		return
	}
	bindIP := net.ParseIP(strings.Trim(bindHost, "[]"))
	if bindIP != nil && bindIP.IsLoopback() && advertiseIP != nil && !advertiseIP.IsLoopback() {
		logger.Warn("worker 绑定在回环地址，Server 无法通过 advertise-url 访问；请修改 --listen",
			"listen", options.Listen, "worker_url", options.AdvertiseURL)
	}
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}
