package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"

	"personal-ai-assistant/internal/agent"
	"personal-ai-assistant/internal/config"
	"personal-ai-assistant/internal/gateway"
	"personal-ai-assistant/internal/memory"
	"personal-ai-assistant/internal/store"
	"personal-ai-assistant/internal/tools"
	"personal-ai-assistant/internal/tools/web"
)

const (
	userID       = "local"
	channel      = "cli"
	systemPrompt = "Ты персональный ИИ-ассистент разработчика. Отвечай кратко и по делу. Если нужны фактические данные или действия — используй доступные инструменты. Изменения файлов и выполнение shell-команд требуют подтверждения пользователя: если вызов отклонён, не повторяй его, а уточни у пользователя, что сделать."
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

	printBanner(session.ID)
	stdin := bufio.NewReader(os.Stdin)

	registry, err := tools.NewRegistry(".")
	if err != nil {
		return fmt.Errorf("init tools registry: %w", err)
	}
	cleanupTools := tools.RegisterExtensions(ctx, registry, cfg, logger)
	defer cleanupTools()

	// Веб-инструменты зависят от внешнего сервиса (SearXNG), поэтому регистрируются здесь.
	webCfg := web.Config{SearchURL: cfg.SearchURL}
	registry.Register(web.NewSearch(webCfg))
	registry.Register(web.NewFetch(webCfg))

	instructions, err := registry.LoadInstructions()
	if err != nil {
		return fmt.Errorf("load workspace instructions: %w", err)
	}
	fullSystemPrompt := agent.AppendSkills(agent.BuildSystemPrompt(systemPrompt, instructions), registry.SkillsPrompt())

	gw := gateway.NewClient(cfg.LiteLLMURL, cfg.LiteLLMMasterKey)

	memSvc := memory.NewService(st, gw, memory.Config{
		Enabled:  cfg.MemoryEnabled,
		Model:    cfg.EmbeddingModel,
		Dims:     cfg.EmbeddingDims,
		TopK:     cfg.MemoryTopK,
		MinScore: cfg.MemoryMinScore,
		MaxChars: cfg.MemoryMaxChars,
	}, logger)
	if cfg.MemoryEnabled {
		registry.Register(memory.NewSaveTool(memSvc, userID))
	}

	runner := agent.NewRunner(agent.Config{
		Model:        cfg.DefaultModel,
		SystemPrompt: fullSystemPrompt,
		MaxSteps:     6,
		HistoryLimit: messageLimit,
		Approver:     newInteractiveApprover(stdin, os.Stdout),
		Summary: agent.SummaryConfig{
			Enabled:       cfg.SummaryEnabled,
			AfterMessages: cfg.SummaryAfterMessages,
			KeepRecent:    cfg.SummaryKeepRecent,
			MaxChars:      cfg.SummaryMaxChars,
		},
	}, st, gw, registry, memSvc, logger)

	for {
		fmt.Print("Сообщение: ")
		line, readErr := stdin.ReadString('\n')
		if readErr != nil && strings.TrimSpace(line) == "" {
			if readErr != io.EOF {
				return fmt.Errorf("read input: %w", readErr)
			}
			fmt.Println()
			return nil
		}
		prompt := strings.TrimSpace(line)
		switch prompt {
		case "":
			continue
		case "/exit", "/quit":
			fmt.Println("Выход.")
			return nil
		}

		res, err := runner.RunTurn(ctx, session.ID, prompt)
		if err != nil {
			fmt.Printf("\n[ошибка хода] %v\n\n", err)
			continue
		}

		fmt.Printf("\nОтвет ассистента (шагов: %d):\n%s\n\n", res.Steps, res.Reply)
		runner.CompactHistory(ctx, session.ID)
	}
}

// printBanner выводит шапку CLI: режим работы и подсказки по командам.
func printBanner(sessionID any) {
	sid := fmt.Sprintf("%s", sessionID)
	if len(sid) > 8 {
		sid = sid[:8]
	}
	fmt.Println("=== Персональный ИИ-ассистент разработчика (CLI) ===")
	fmt.Printf("Сессия: %s. /exit — выход.\n\n", sid)
}
