package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"mahoujin/server/internal/api"
	"mahoujin/server/internal/provider"
	"mahoujin/server/internal/provider/comfyui"
	"mahoujin/server/internal/scheduler"
	"mahoujin/server/internal/store"
)

type commandOptions struct {
	address     string
	token       string
	clientToken string
}

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)
	options, err := parseCommandOptions(os.Args[1:])
	if errors.Is(err, flag.ErrHelp) {
		return
	}
	if err == nil {
		err = run(logger, options)
	}
	if err != nil {
		logger.Error("server stopped", "error", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger, options commandOptions) error {
	dataDir := environment("MAHOUJIN_DATA_DIR", "./data")
	webDir := resolveWebDir(os.Getenv("MAHOUJIN_WEB_DIR"))
	if options.token == "" && !isLoopbackAddress(options.address) {
		return fmt.Errorf("监听非回环地址时必须设置 --token 或 MAHOUJIN_API_TOKEN")
	}
	absoluteDataDir, err := filepath.Abs(dataDir)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(absoluteDataDir, 0o750); err != nil {
		return fmt.Errorf("create data directory: %w", err)
	}
	databasePath := environment("MAHOUJIN_DATABASE", filepath.Join(absoluteDataDir, "mahoujin.db"))
	database, err := store.Open(databasePath)
	if err != nil {
		return err
	}
	defer database.Close()

	comfyClient := comfyui.NewClient()
	comfyClient.HTTPClient = provider.NewAgentHTTPClient(options.clientToken)
	providers := provider.NewRegistry(comfyClient, provider.YuE2{})
	jobs := scheduler.New(database, providers, absoluteDataDir, logger)
	application := api.New(database, jobs, options.token, webDir, logger)
	application.SetClientToken(options.clientToken)
	if options.clientToken == "" {
		logger.Warn("未配置 client token", "hint", "生成资源由 mahoujin-client 上报；没有 client token 时调度器不会有可用节点")
	}
	server := &http.Server{
		Addr: options.address, Handler: application, ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout: 120 * time.Second, MaxHeaderBytes: 1 << 20,
	}
	listener, err := net.Listen("tcp", options.address)
	if err != nil {
		return fmt.Errorf("监听 %s 失败：%w", options.address, err)
	}
	defer listener.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	errorsChannel := make(chan error, 2)
	go func() {
		if err := jobs.Run(ctx); err != nil {
			errorsChannel <- fmt.Errorf("scheduler: %w", err)
			return
		}
		errorsChannel <- nil
	}()
	go func() {
		logStartup(logger, options.address, absoluteDataDir, webDir, options.token != "")
		err := server.Serve(listener)
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
		errorsChannel <- err
	}()
	var runErr error
	select {
	case <-ctx.Done():
	case err := <-errorsChannel:
		if err != nil {
			runErr = err
		}
		stop()
	}
	shutdownContext, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := server.Shutdown(shutdownContext); err != nil && runErr == nil {
		runErr = err
	}
	if err := <-errorsChannel; err != nil && runErr == nil {
		runErr = err
	}
	return runErr
}

func logStartup(logger *slog.Logger, address, dataDir, webDir string, authEnabled bool) {
	localURL, wildcard := localAccessURL(address)
	message := "Mahoujin 控制台已启动"
	urlPath := ""
	if webDir == "" {
		message = "Mahoujin API 已启动"
		urlPath = "/api/v1/health"
	}
	logger.Info(message, "url", localURL+urlPath, "address", address, "data_dir", dataDir, "web_dir", webDir, "auth_enabled", authEnabled)
	if wildcard {
		for _, networkURL := range networkAccessURLs(address) {
			logger.Info("局域网访问", "url", networkURL+urlPath)
		}
	}
	if webDir == "" {
		logger.Warn("Web 控制台未启用", "hint", "将 MAHOUJIN_WEB_DIR 指向包含 index.html 的 web 目录，或把 web 目录放到程序旁边")
	}
}

func localAccessURL(address string) (string, bool) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return "http://" + address, false
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	if host == "" || (ip != nil && ip.IsUnspecified()) {
		return "http://" + net.JoinHostPort("localhost", port), true
	}
	return "http://" + net.JoinHostPort(host, port), false
}

func networkAccessURLs(address string) []string {
	_, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil
	}
	interfaceAddresses, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	unique := make(map[string]struct{})
	for _, interfaceAddress := range interfaceAddresses {
		ip, _, err := net.ParseCIDR(interfaceAddress.String())
		if err != nil {
			continue
		}
		ipv4 := ip.To4()
		if ipv4 == nil || !ipv4.IsGlobalUnicast() || ipv4.IsLoopback() || ipv4.IsLinkLocalUnicast() {
			continue
		}
		unique[ipv4.String()] = struct{}{}
	}
	urls := make([]string, 0, len(unique))
	for ip := range unique {
		urls = append(urls, "http://"+net.JoinHostPort(ip, port))
	}
	sort.Strings(urls)
	return urls
}

func resolveWebDir(configured string) string {
	if strings.TrimSpace(configured) != "" {
		return configured
	}
	executable, err := os.Executable()
	if err != nil {
		return ""
	}
	return webDirBesideExecutable(executable)
}

func webDirBesideExecutable(executable string) string {
	webDir := filepath.Join(filepath.Dir(executable), "web")
	info, err := os.Stat(filepath.Join(webDir, "index.html"))
	if err != nil || !info.Mode().IsRegular() {
		return ""
	}
	return webDir
}

func parseCommandOptions(arguments []string) (commandOptions, error) {
	defaultAddress := environment("MAHOUJIN_ADDR", "127.0.0.1:8080")
	defaultHost, defaultPortText, err := net.SplitHostPort(defaultAddress)
	if err != nil {
		return commandOptions{}, fmt.Errorf("MAHOUJIN_ADDR 格式无效：%w", err)
	}
	defaultPort, err := strconv.Atoi(defaultPortText)
	if err != nil || defaultPort < 1 || defaultPort > 65535 {
		return commandOptions{}, fmt.Errorf("MAHOUJIN_ADDR 端口无效：%q", defaultPortText)
	}

	flags := flag.NewFlagSet("mahoujin", flag.ContinueOnError)
	host := flags.String("host", defaultHost, "HTTP 监听地址")
	port := flags.Int("port", defaultPort, "HTTP 监听端口")
	token := flags.String("token", "", "API Bearer token（默认使用 MAHOUJIN_API_TOKEN）")
	clientToken := flags.String("client-token", "", "client 心跳专用 token（默认使用 MAHOUJIN_CLIENT_TOKEN）")
	if err := flags.Parse(arguments); err != nil {
		return commandOptions{}, err
	}
	if flags.NArg() != 0 {
		return commandOptions{}, fmt.Errorf("无法识别的位置参数：%s", strings.Join(flags.Args(), " "))
	}
	if *port < 1 || *port > 65535 {
		return commandOptions{}, fmt.Errorf("端口必须在 1-65535 之间：%d", *port)
	}
	tokenValue := os.Getenv("MAHOUJIN_API_TOKEN")
	clientTokenValue := os.Getenv("MAHOUJIN_CLIENT_TOKEN")
	flags.Visit(func(current *flag.Flag) {
		switch current.Name {
		case "token":
			tokenValue = *token
		case "client-token":
			clientTokenValue = *clientToken
		}
	})
	return commandOptions{
		address: net.JoinHostPort(strings.TrimSpace(*host), strconv.Itoa(*port)),
		token:   tokenValue, clientToken: clientTokenValue,
	}, nil
}

func environment(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}

func isLoopbackAddress(address string) bool {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}
