package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"personal-ai-assistant/internal/agent"
	"personal-ai-assistant/internal/config"
	"personal-ai-assistant/internal/gateway"
	"personal-ai-assistant/internal/memory"
	"personal-ai-assistant/internal/store"
	"personal-ai-assistant/internal/tools"
	"personal-ai-assistant/internal/worker"
)

const (
	defaultUserID = "local"
	messageLimit  = 50
	systemPrompt  = "Ты персональный ИИ-ассистент разработчика, выполняющий фоновые задачи из очереди. Отвечай кратко и по делу."
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := run(logger); err != nil {
		logger.Error("worker failed", "err", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger) error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	st, err := store.New(ctx, cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("connect to database: %w", err)
	}
	defer st.Close()

	fileReg, err := tools.NewRegistry(".")
	if err != nil {
		return fmt.Errorf("init tools registry: %w", err)
	}
	cleanupTools := tools.RegisterExtensions(ctx, fileReg, cfg, logger)
	defer cleanupTools()

	gw := gateway.NewClient(cfg.LiteLLMURL, cfg.LiteLLMMasterKey)
	recaller := memory.NewService(st, gw, memory.Config{
		// Если в cmd/cli/main.go или internal/memory уже заданы поля memory.Config, сверь их названия там
	}, logger)

	runner := agent.NewRunner(agent.Config{
		Model:        cfg.DefaultModel,
		SystemPrompt: systemPrompt,
		MaxSteps:     cfg.MaxAgentSteps,
		HistoryLimit: messageLimit,
	}, st, gw, fileReg, recaller, logger)

	handler := worker.NewAgentHandler(st, runner, defaultUserID, logger)
	pool := worker.NewPool(worker.Config{
		Workers:      3,
		BatchSize:    6,
		PollInterval: 2 * time.Second,
		TaskTimeout:  2 * time.Minute,
	}, st, handler, logger)

	logger.Info("starting background task worker pool", "workers", 3)
	pool.Run(ctx)
	logger.Info("background task worker stopped cleanly")
	return nil
}
