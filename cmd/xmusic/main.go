package main

import (
	"context"
	"flag"
	"log/slog"
	"os"
	"os/signal"
	"runtime/debug"
	"syscall"
	"time"

	"xmusic/internal/app"
)

func main() {
	if os.Getenv("GOGC") == "" {
		debug.SetGCPercent(50)
	}
	if os.Getenv("GOMEMLIMIT") == "" {
		debug.SetMemoryLimit(200 << 20)
	}

	cfgPath := flag.String("config", "config.yaml", "path to YAML config file")
	flag.Parse()

	rt, err := app.Start(context.Background(), app.Options{
		ConfigPath: *cfgPath,
	})
	if err != nil {
		slog.Error("start XMusic server failed", "err", err)
		os.Exit(1)
	}

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	select {
	case err := <-rt.Err():
		if err != nil {
			slog.Error("http server failed", "err", err)
			_ = rt.Shutdown(context.Background())
			os.Exit(1)
		}
	case <-sigCh:
	}

	slog.Info("shutting down XMusic server...")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = rt.Shutdown(shutdownCtx)
}
