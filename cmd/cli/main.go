package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"

	"personal-ai-assistant/internal/config"
	"personal-ai-assistant/internal/gateway"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))

	cfg, err := config.Load()
	if err != nil {
		logger.Error("failed to load config", "err", err)
		os.Exit(1)
	}

	client := gateway.NewClient(cfg.LiteLLMURL, cfg.LiteLLMMasterKey)

	resp, err := client.Chat(context.Background(), gateway.ChatRequest{
		Model: cfg.DefaultModel,
		Messages: []gateway.Message{
			{Role: "system", Content: "Ты персональный ИИ-ассистент разработчика. Отвечай кратко и по делу."},
			{Role: "user", Content: "Привет! Проверяю связь через LiteLLM Proxy. Назови 1 главную задачу ИИ-агента."},
		},
	})
	if err != nil {
		logger.Error("gateway call failed", "err", err)
		os.Exit(1)
	}

	msg := resp.Choices[0].Message
	logger.Info("gateway call succeeded",
		"prompt_tokens", resp.Usage.PromptTokens,
		"completion_tokens", resp.Usage.CompletionTokens,
		"total_tokens", resp.Usage.TotalTokens,
	)
	fmt.Println("\nОтвет ассистента:\n" + msg.Content)
}
