// Package main - точка входа: читает конфиг, собирает контейнер, запускает
// его и ждёт сигнала остановки.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/Kerefall/template/internal/config"
	"github.com/Kerefall/template/internal/container"
	"github.com/Kerefall/template/internal/infra/telemetry"
)

func main() {
	if err := run(); err != nil {
		// Конфиг мог не загрузиться, поэтому логгер здесь свой, но формат тот же:
		// JSON в stdout. Это единственное место, где пишется причина выхода.
		telemetry.NewLogger(slog.LevelInfo, telemetry.DefaultServiceName).
			Error("service failed", "error", err)
		os.Exit(1)
	}
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cfg, err := config.LoadConfig()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	c, err := container.New(ctx, cfg)
	if err != nil {
		return err
	}

	return c.Run(ctx)
}
