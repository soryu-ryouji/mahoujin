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

	"mahoujin/logging"
	"mahoujin/server/internal/api"
	"mahoujin/server/internal/catalog"
	"mahoujin/server/internal/config"
	"mahoujin/server/internal/provider"
	"mahoujin/server/internal/scheduler"
	"mahoujin/server/internal/store"
)

type commandOptions struct {
	logs                 logging.Options
	address              string
	token                string
	legacyTokens         []string
	clientToken          string
	dataDir              string
	database             string
	webDir               string
	runtimeFile          string
	historyRetentionDays int
	checkConfig          bool
}

// Set by release builds with -ldflags "-X main.version=x.y.z".
var version = "0.0.0"

func main() {
	if len(os.Args) == 2 && os.Args[1] == "--version" {
		fmt.Println(version)
		return
	}
	if handled, err := runServerSubcommand(os.Args[1:]); handled {
		if errors.Is(err, flag.ErrHelp) {
			return
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	options, err := parseCommandOptions(os.Args[1:])
	if errors.Is(err, flag.ErrHelp) {
		return
	}
	logger, logErr := options.logs.Logger("Server", options.token, options.clientToken)
	if logErr != nil {
		fmt.Fprintln(os.Stderr, logErr)
		os.Exit(1)
	}
	slog.SetDefault(logger)
	if err == nil {
		err = run(logger, options)
	}
	if err != nil {
		logger.Error("服务异常退出", "error", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger, options commandOptions) error {
	dataDir := options.dataDir
	if strings.TrimSpace(dataDir) == "" {
		dataDir = "./data"
	}
	webDir := resolveWebDir(options.webDir)
	absoluteDataDir, err := filepath.Abs(dataDir)
	if err != nil {
		return err
	}
	options.token, err = resolveAdminToken(logger, options, absoluteDataDir, webDir)
	if err != nil {
		return err
	}
	var resources *catalog.Catalog
	if options.runtimeFile != "" {
		credentials := append([]string{options.token, options.clientToken}, options.legacyTokens...)
		resources, err = catalog.Open(options.runtimeFile, credentials...)
		if err != nil {
			return fmt.Errorf("加载资源目录: %w", err)
		}
	}
	if options.clientToken == "" {
		logger.Warn("未配置 client token", "hint", "未启用 Client 心跳，无法接收执行能力")
	}
	if options.checkConfig {
		if info, err := os.Stat(absoluteDataDir); err == nil && !info.IsDir() {
			return fmt.Errorf("data_dir 不是目录：%s", absoluteDataDir)
		} else if err != nil && !os.IsNotExist(err) {
			return err
		}
		logger.Info("配置检查通过，未写入文件或下载资源", "catalog_enabled", resources != nil, "bundles", len(resources.Snapshot().Uncached))
		return nil
	}
	if err := os.MkdirAll(absoluteDataDir, 0o750); err != nil {
		return fmt.Errorf("create data directory: %w", err)
	}
	databasePath := strings.TrimSpace(options.database)
	if databasePath == "" {
		databasePath = filepath.Join(absoluteDataDir, "mahoujin.db")
	}
	database, err := store.Open(databasePath)
	if err != nil {
		return err
	}
	defer database.Close()

	providers := provider.NewRemoteRegistry(options.clientToken, database)
	jobs := scheduler.New(database, providers, absoluteDataDir, logger)
	jobs.SetHistoryRetentionDays(options.historyRetentionDays)
	if err := jobs.RecoverHistoryCleanup(context.Background()); err != nil {
		return fmt.Errorf("恢复历史清理暂存批次: %w", err)
	}
	application := api.New(database, jobs, options.token, webDir, logger)
	application.SetClientToken(options.clientToken)
	application.SetUpdateDir(filepath.Join(absoluteDataDir, "client-updates"))
	if resources != nil {
		application.SetCatalog(resources)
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
	if err := database.ResetClientRoutes(context.Background()); err != nil {
		return fmt.Errorf("隔离旧资源路由: %w", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if resources != nil {
		plans, err := database.Deployments(ctx)
		if err != nil {
			return fmt.Errorf("读取已分配资源: %w", err)
		}
		resources.Restore(plans)
		done := make(chan struct{})
		go func() { defer close(done); resources.Run(ctx, logger) }()
		defer func() { stop(); <-done }()
	}
	logStartup(logger, options.address, absoluteDataDir, webDir, options.token != "")
	errorsChannel := make(chan error, 2)
	go func() {
		if err := jobs.Run(ctx); err != nil {
			errorsChannel <- fmt.Errorf("scheduler: %w", err)
			return
		}
		errorsChannel <- nil
	}()
	go func() {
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
	if runErr == nil {
		logger.Info("服务已停止")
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
	logger.Info(message, "url", localURL+urlPath, "auth_enabled", authEnabled)
	logger.Debug("运行配置", "address", address, "data_dir", dataDir, "web_dir", webDir)
	if wildcard {
		for _, networkURL := range networkAccessURLs(address) {
			logger.Info("局域网访问", "url", networkURL+urlPath)
		}
	}
	if webDir == "" {
		logger.Debug("仅启用 API", "hint", "设置 MAHOUJIN_WEB_DIR 可启用控制台")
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

const defaultConfigName = "mahoujin.toml"

func parseCommandOptions(arguments []string) (commandOptions, error) {
	configFile := configPath(arguments)
	file, err := loadConfigFile(configFile)
	if err != nil {
		return commandOptions{}, err
	}
	configDir := ""
	if path := strings.TrimPrefix(configFile, "required:"); path != "" {
		configDir = filepath.Dir(path)
	}
	// Relative paths in the file are relative to the file itself, so a
	// release directory works even when the server is started from elsewhere.
	resolveConfigRelative := func(value string) string {
		value = strings.TrimSpace(value)
		if value == "" || filepath.IsAbs(value) || configDir == "" {
			return value
		}
		return filepath.Join(configDir, value)
	}

	defaultHost := "127.0.0.1"
	defaultPort := 8080
	if file.Host != nil {
		defaultHost = strings.TrimSpace(*file.Host)
	}
	if file.Port != nil {
		defaultPort = *file.Port
	}
	// MAHOUJIN_ADDR overrides both host and port from the file.
	if value := strings.TrimSpace(os.Getenv("MAHOUJIN_ADDR")); value != "" {
		host, portText, splitErr := net.SplitHostPort(value)
		if splitErr != nil {
			return commandOptions{}, fmt.Errorf("MAHOUJIN_ADDR 格式无效：%w", splitErr)
		}
		parsedPort, parseErr := strconv.Atoi(portText)
		if parseErr != nil {
			return commandOptions{}, fmt.Errorf("MAHOUJIN_ADDR 端口无效：%q", portText)
		}
		defaultHost, defaultPort = host, parsedPort
	}
	if defaultPort < 1 || defaultPort > 65535 {
		return commandOptions{}, fmt.Errorf("监听端口必须在 1-65535 之间：%d", defaultPort)
	}

	defaultToken := strings.TrimSpace(file.Token)
	if value := strings.TrimSpace(os.Getenv("MAHOUJIN_ADMIN_TOKEN")); value != "" {
		defaultToken = value
	}
	defaultClientToken := strings.TrimSpace(file.ClientToken)
	if value := strings.TrimSpace(os.Getenv("MAHOUJIN_CLIENT_TOKEN")); value != "" {
		defaultClientToken = value
	}

	dataDir := resolveConfigRelative(file.DataDir)
	if value := strings.TrimSpace(os.Getenv("MAHOUJIN_DATA_DIR")); value != "" {
		dataDir = value
	}
	if dataDir == "" {
		if configDir != "" {
			dataDir = filepath.Join(configDir, "data")
		} else {
			dataDir = "./data"
		}
	}
	database := resolveConfigRelative(file.Database)
	if value := strings.TrimSpace(os.Getenv("MAHOUJIN_DATABASE")); value != "" {
		database = value
	}
	webDir := resolveConfigRelative(file.WebDir)
	if value := strings.TrimSpace(os.Getenv("MAHOUJIN_WEB_DIR")); value != "" {
		webDir = value
	}
	historyRetentionDays := file.HistoryRetentionDays
	if value := strings.TrimSpace(os.Getenv("MAHOUJIN_HISTORY_RETENTION_DAYS")); value != "" {
		parsed, parseErr := strconv.Atoi(value)
		if parseErr != nil {
			return commandOptions{}, fmt.Errorf("MAHOUJIN_HISTORY_RETENTION_DAYS 必须是整数天数：%q", value)
		}
		historyRetentionDays = parsed
	}
	if historyRetentionDays < 0 || historyRetentionDays > 36500 {
		return commandOptions{}, fmt.Errorf("历史保留天数必须在 0-36500 之间：%d", historyRetentionDays)
	}

	flags := flag.NewFlagSet("mahoujin", flag.ContinueOnError)
	flags.Usage = func() {
		fmt.Fprintf(flags.Output(), "用法：mahoujin [选项]\n")
		fmt.Fprintf(flags.Output(), "      %s\n\n", initConfigUsage)
		flags.PrintDefaults()
	}
	flags.String("config", "", "Server TOML 配置文件路径（默认读取当前目录或程序目录的 "+defaultConfigName+"）")
	checkConfig := flags.Bool("check-config", false, "检查本地配置、资源目录和管线后退出，不监听或下载")
	host := flags.String("host", defaultHost, "HTTP 监听地址")
	port := flags.Int("port", defaultPort, "HTTP 监听端口")
	token := flags.String("admin-token", defaultToken, "内置管理员凭据（默认使用 admin_token 或 MAHOUJIN_ADMIN_TOKEN）")
	legacyToken := flags.String("token", "", "旧版共享凭据，已停用，请使用 --admin-token 并设置新值")
	clientToken := flags.String("client-token", defaultClientToken, "Client 心跳、下载和执行接口的 token（默认使用配置文件或 MAHOUJIN_CLIENT_TOKEN）")
	historyRetention := flags.Int("history-retention-days", historyRetentionDays, "终态任务与产物自动保留天数，0 关闭自动清理")
	// Never print tokens from the configuration or environment in --help.
	flags.Lookup("admin-token").DefValue = ""
	flags.Lookup("client-token").DefValue = ""
	logs := logging.Bind(flags, file.LogFormat, file.LogLevel)
	if err := flags.Parse(arguments); err != nil {
		return commandOptions{}, err
	}
	if flags.NArg() != 0 {
		return commandOptions{}, fmt.Errorf("无法识别的位置参数：%s", strings.Join(flags.Args(), " "))
	}
	if *port < 1 || *port > 65535 {
		return commandOptions{}, fmt.Errorf("端口必须在 1-65535 之间：%d", *port)
	}
	if *historyRetention < 0 || *historyRetention > 36500 {
		return commandOptions{}, fmt.Errorf("历史保留天数必须在 0-36500 之间：%d", *historyRetention)
	}
	return commandOptions{
		logs:                 *logs,
		address:              net.JoinHostPort(strings.TrimSpace(*host), strconv.Itoa(*port)),
		token:                strings.TrimSpace(*token),
		legacyTokens:         []string{strings.TrimSpace(file.LegacyToken), strings.TrimSpace(*legacyToken), strings.TrimSpace(os.Getenv("MAHOUJIN_API_TOKEN"))},
		clientToken:          strings.TrimSpace(*clientToken),
		dataDir:              dataDir,
		database:             database,
		webDir:               webDir,
		runtimeFile:          resolveConfigRelative(file.RuntimeFile),
		historyRetentionDays: *historyRetention,
		checkConfig:          *checkConfig,
	}, nil
}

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
	if value := strings.TrimSpace(os.Getenv("MAHOUJIN_CONFIG")); value != "" {
		return "required:" + value
	}
	if path, ok := findConfigFile("", defaultConfigName); ok {
		return path
	}
	if executable, err := os.Executable(); err == nil {
		if path, ok := findConfigFile(filepath.Dir(executable), defaultConfigName); ok {
			return path
		}
	}
	return ""
}

func findConfigFile(directory, name string) (string, bool) {
	candidate := name
	if directory != "" {
		candidate = filepath.Join(directory, name)
	}
	if info, err := os.Stat(candidate); err == nil && info.Mode().IsRegular() {
		return candidate, true
	}
	return "", false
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
