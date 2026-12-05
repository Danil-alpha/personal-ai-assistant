package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"personal-ai-assistant/internal/agent-tools"
	"personal-ai-assistant/internal/config"
	"personal-ai-assistant/internal/gateway"
	"personal-ai-assistant/internal/store"
	"personal-ai-assistant/internal/tools"
	"personal-ai-assistant/internal/tools/filetools"
	"personal-ai-assistant/internal/worker"
)

const (
	defaultUserID = "local"
	messageLimit  = 50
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
		return fmt.Errorf("init file tools registry: %w", err)
	}

	agentsMD, err := agent.LoadAgentsMD(".")
	if err != nil {
		logger.Warn("failed to load AGENTS.md", "err", err)
	}

	basePrompt := "Ты персональный ИИ-ассистент разработчика, выполняющий фоновые задачи из очереди. Отвечай кратко и по делу."
	fullSystemPrompt := agent.BuildSystemPrompt(basePrompt, agentsMD, "")

	gw := gateway.NewClient(cfg.LiteLLMURL, cfg.LiteLLMMasterKey)
	registry := agent.NewRegistry(
		agent.CurrentTimeTool{},
		agent.FromExternalTool(filetools.NewReadFile(fileReg.Root())),
		agent.FromExternalTool(filetools.NewListDir(fileReg.Root())),
		agent.FromExternalTool(filetools.NewSearchFiles(fileReg.Root())),
	)
	runner := agent.NewRunner(agent.Config{
		Model:        cfg.DefaultModel,
		SystemPrompt: fullSystemPrompt,
		MaxSteps:     6,
		HistoryLimit: messageLimit,
	}, st, gw, registry, logger)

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
