package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"personal-ai-assistant/internal/agent"
	"personal-ai-assistant/internal/config"
	"personal-ai-assistant/internal/gateway"
	"personal-ai-assistant/internal/memory"
	"personal-ai-assistant/internal/reminders"
	"personal-ai-assistant/internal/store"
	"personal-ai-assistant/internal/telegram"
	"personal-ai-assistant/internal/tools"
	"personal-ai-assistant/internal/tools/github"
)

const (
	messageLimit = 50
	systemPrompt = "Ты персональный ИИ-ассистент разработчика, работающий в Telegram. Отвечай кратко, по делу и без разметки Markdown: сообщения уходят обычным текстом, поэтому списки делай строками с дефисом, а код - отступом. Если нужны фактические данные или действия - используй доступные инструменты. Изменения файлов и команды требуют подтверждения кнопками: если вызов отклонён, не повторяй его, а уточни у пользователя, что сделать."
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := run(logger); err != nil {
		logger.Error("telegram bot failed", "err", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger) error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	if strings.TrimSpace(cfg.TelegramBotToken) == "" {
		return errors.New("TELEGRAM_BOT_TOKEN не задан")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	st, err := store.New(ctx, cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("connect to database: %w", err)
	}
	defer st.Close()

	registry, err := tools.NewRegistry(".")
	if err != nil {
		return fmt.Errorf("init tools registry: %w", err)
	}
	cleanupTools := tools.RegisterExtensions(ctx, registry, cfg, logger)
	defer cleanupTools()

	// GitHub REST API: чтение без подтверждения, изменения - с подтверждением кнопками.
	githubCfg := github.Config{Token: cfg.GitHubToken, BaseURL: cfg.GitHubAPIURL}
	registry.Register(github.NewRead(githubCfg))
	registry.Register(github.NewWrite(githubCfg))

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
	// Воспоминания в боте общие: они привязаны к пользователю из конфига, а не к чату.
	if cfg.MemoryEnabled {
		registry.Register(memory.NewSaveTool(memSvc, memoryUserID(cfg)))
	}

	// Напоминания: инструмент пишет в общую очередь tasks, доставку выполняет поллер ниже.
	registry.Register(reminders.NewTool(st))

	client := telegram.NewClient(cfg.TelegramBotToken)
	// Approver создаётся заранее: он же обрабатывает нажатия кнопок в polling-цикле.
	approver := telegram.NewChannelApprover(client, 0, logger)

	runner := agent.NewRunner(agent.Config{
		Model:        cfg.DefaultModel,
		SystemPrompt: fullSystemPrompt,
		MaxSteps:     cfg.MaxAgentSteps,
		HistoryLimit: messageLimit,
		Approver:     approver,
		Summary: agent.SummaryConfig{
			Enabled:       cfg.SummaryEnabled,
			AfterMessages: cfg.SummaryAfterMessages,
			KeepRecent:    cfg.SummaryKeepRecent,
			MaxChars:      cfg.SummaryMaxChars,
		},
	}, st, gw, registry, memSvc, logger)

	bot, err := telegram.New(telegram.Options{
		Client:         client,
		Runner:         runner,
		Store:          st,
		Approver:       approver,
		AllowedUserIDs: cfg.TelegramAllowedUsers,
		Logger:         logger,
	})
	if err != nil {
		return fmt.Errorf("init telegram bot: %w", err)
	}

	// Доставка напоминаний - сам бот: поллер в этом же процессе забирает дозревшие задачи
	// kind=reminder и шлёт их в чат, поэтому cmd/worker для них не нужен.
	notifier := reminders.NotifierFunc(func(ctx context.Context, chatID int64, text string) error {
		_, err := client.SendMessage(ctx, telegram.SendMessageParams{ChatID: chatID, Text: text})
		return err
	})
	go reminders.NewPoller(st, notifier, reminders.ChannelTelegram, logger).Run(ctx)

	logger.Info("starting telegram bot",
		"model", cfg.DefaultModel,
		"allowed_users", len(cfg.TelegramAllowedUsers),
		"memory_enabled", cfg.MemoryEnabled,
	)
	return bot.Run(ctx)
}

// memoryUserID возвращает идентификатор пользователя для воспоминаний.
// В Telegram чатов может быть несколько, поэтому воспоминания привязываются к первому
// разрешённому пользователю, а при пустом списке - к общей записи "telegram".
func memoryUserID(cfg *config.Config) string {
	if len(cfg.TelegramAllowedUsers) > 0 {
		if id := strings.TrimSpace(cfg.TelegramAllowedUsers[0]); id != "" {
			return id
		}
	}
	return "telegram"
}
