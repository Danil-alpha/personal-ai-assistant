package main

import (
	"bufio"
	"context"
	"fmt"
	"log/slog"
	"os"
	"strings"

	"personal-ai-assistant/internal/agent-tools"
	"personal-ai-assistant/internal/config"
	"personal-ai-assistant/internal/gateway"
	"personal-ai-assistant/internal/store"
	"personal-ai-assistant/internal/tools"
	"personal-ai-assistant/internal/tools/filetools"
)

const (
	userID       = "local"
	channel      = "cli"
	systemPrompt = "Ты персональный ИИ-ассистент разработчика. Отвечай кратко и по делу. Если нужны фактические данные или действия — используй доступные инструменты."
	messageLimit = 50
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := run(logger); err != nil {
		logger.Error("assistant failed", "err", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger) error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	ctx := context.Background()
	st, err := store.New(ctx, cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("connect to database: %w", err)
	}
	defer st.Close()

	session, err := st.GetOrCreateSession(ctx, userID, channel)
	if err != nil {
		return fmt.Errorf("get or create session: %w", err)
	}

	fmt.Print("Сообщение: ")
	scanner := bufio.NewScanner(os.Stdin)
	if !scanner.Scan() {
		if err := scanner.Err(); err != nil {
			return fmt.Errorf("read input: %w", err)
		}
		return fmt.Errorf("пустой ввод")
	}
	prompt := strings.TrimSpace(scanner.Text())
	if prompt == "" {
		return fmt.Errorf("пустое сообщение")
	}

	fileReg, err := tools.NewRegistry(".")
	if err != nil {
		return fmt.Errorf("init file tools registry: %w", err)
	}

	agentsMD, err := agent.LoadAgentsMD(".")
	if err != nil {
		logger.Warn("failed to load AGENTS.md", "err", err)
	}
	fullSystemPrompt := agent.BuildSystemPrompt(systemPrompt, agentsMD, session.Summary)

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

	res, err := runner.RunTurn(ctx, session.ID, prompt)
	if err != nil {
		return fmt.Errorf("run agent turn: %w", err)
	}

	fmt.Printf("\nОтвет ассистента (шагов: %d):\n%s\n", res.Steps, res.Reply)
	return nil
}
