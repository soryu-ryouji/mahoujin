package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"mahoujin/server/internal/api"
	"mahoujin/server/internal/provider"
	"mahoujin/server/internal/provider/comfyui"
	"mahoujin/server/internal/scheduler"
	"mahoujin/server/internal/store"
)

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)
	if err := run(logger); err != nil {
		logger.Error("controller stopped", "error", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger) error {
	address := environment("MAHOUJIN_ADDR", "127.0.0.1:8080")
	dataDir := environment("MAHOUJIN_DATA_DIR", "./data")
	webDir := os.Getenv("MAHOUJIN_WEB_DIR")
	token := os.Getenv("MAHOUJIN_API_TOKEN")
	if token == "" && !isLoopbackAddress(address) {
		return fmt.Errorf("监听非回环地址时必须设置 MAHOUJIN_API_TOKEN")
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

	providers := provider.NewRegistry(comfyui.NewClient(), provider.YuE2{})
	jobs := scheduler.New(database, providers, absoluteDataDir, logger)
	application := api.New(database, jobs, token, webDir, logger)
	server := &http.Server{
		Addr: address, Handler: application, ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout: 120 * time.Second, MaxHeaderBytes: 1 << 20,
	}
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
		logger.Info("controller listening", "address", address, "data_dir", absoluteDataDir, "auth_enabled", token != "")
		err := server.ListenAndServe()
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
