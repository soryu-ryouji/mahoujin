package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"regexp"
	"strings"
	"syscall"
	"time"

	"mahoujin/client/internal/heartbeat"
	"mahoujin/client/internal/metrics"
	"mahoujin/client/internal/transport"
)

type clientConfig struct {
	ServerURL string
	ClientID  string
	HostID    string
	Token     string
	NvidiaSMI string
	Interval  time.Duration
	Once      bool
}

var clientNamePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$`)

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)
	config, err := parseClientConfig(os.Args[1:])
	if errors.Is(err, flag.ErrHelp) {
		return
	}
	if err == nil {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		err = runClient(ctx, logger, config)
	}
	if err != nil {
		logger.Error("mahoujin-client stopped", "error", err)
		os.Exit(1)
	}
}

func parseClientConfig(arguments []string) (clientConfig, error) {
	hostname, _ := os.Hostname()
	flags := flag.NewFlagSet("mahoujin-client", flag.ContinueOnError)
	server := flags.String("server", clientEnvironment("MAHOUJIN_SERVER_URL", ""), "Mahoujin Server HTTP(S) 地址")
	clientID := flags.String("client-id", clientEnvironment("MAHOUJIN_CLIENT_ID", hostname), "客户端唯一标识")
	hostID := flags.String("host-id", clientEnvironment("MAHOUJIN_CLIENT_HOST_ID", hostname), "物理主机 hostId")
	token := flags.String("token", "", "client 心跳 token（默认使用 MAHOUJIN_CLIENT_TOKEN）")
	nvidiaSMI := flags.String("nvidia-smi", clientEnvironment("MAHOUJIN_NVIDIA_SMI", "nvidia-smi"), "nvidia-smi 可执行文件路径")
	interval := flags.Duration("interval", 5*time.Second, "心跳间隔，范围 2s-10s")
	once := flags.Bool("once", false, "只采集并上报一次")
	if err := flags.Parse(arguments); err != nil {
		return clientConfig{}, err
	}
	if flags.NArg() != 0 {
		return clientConfig{}, fmt.Errorf("无法识别的位置参数：%s", strings.Join(flags.Args(), " "))
	}
	tokenValue := os.Getenv("MAHOUJIN_CLIENT_TOKEN")
	flags.Visit(func(current *flag.Flag) {
		if current.Name == "token" {
			tokenValue = *token
		}
	})
	parsedURL, err := url.Parse(strings.TrimSpace(*server))
	if err != nil || parsedURL.Host == "" || (parsedURL.Scheme != "http" && parsedURL.Scheme != "https") || parsedURL.User != nil || parsedURL.RawQuery != "" || parsedURL.Fragment != "" {
		return clientConfig{}, fmt.Errorf("--server 必须是有效的 HTTP(S) 地址")
	}
	if !clientNamePattern.MatchString(*clientID) || !clientNamePattern.MatchString(*hostID) {
		return clientConfig{}, fmt.Errorf("client-id 和 host-id 需为 1-64 位字母、数字、点、下划线或连字符")
	}
	if tokenValue == "" {
		return clientConfig{}, fmt.Errorf("必须通过 --token 或 MAHOUJIN_CLIENT_TOKEN 配置 client token")
	}
	if *interval < 2*time.Second || *interval > 10*time.Second {
		return clientConfig{}, fmt.Errorf("心跳间隔必须在 2s-10s 之间")
	}
	if strings.TrimSpace(*nvidiaSMI) == "" {
		return clientConfig{}, fmt.Errorf("nvidia-smi 路径不能为空")
	}
	return clientConfig{
		ServerURL: strings.TrimRight(parsedURL.String(), "/"), ClientID: *clientID, HostID: *hostID,
		Token: tokenValue, NvidiaSMI: *nvidiaSMI, Interval: *interval, Once: *once,
	}, nil
}

func runClient(ctx context.Context, logger *slog.Logger, config clientConfig) error {
	httpClient := &http.Client{Timeout: 10 * time.Second}
	logger.Info("mahoujin-client 已启动", "server", config.ServerURL, "client_id", config.ClientID, "host_id", config.HostID, "interval", config.Interval)
	ticker := time.NewTicker(config.Interval)
	defer ticker.Stop()
	for {
		collectContext, cancel := context.WithTimeout(ctx, 5*time.Second)
		gpus, err := metrics.CollectNVIDIA(collectContext, config.NvidiaSMI)
		cancel()
		if err == nil {
			payload := heartbeat.Payload{ClientID: config.ClientID, HostID: config.HostID, GPUs: gpus}
			err = transport.PostHeartbeat(ctx, httpClient, config.ServerURL, config.Token, payload)
		}
		if err != nil {
			logger.Error("心跳上报失败", "error", err)
		} else {
			logger.Info("心跳上报成功", "gpus", len(gpus))
		}
		if config.Once {
			return err
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

func clientEnvironment(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}
