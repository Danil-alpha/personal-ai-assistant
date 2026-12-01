package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"strings"

	"personal-ai-assistant/internal/config"
	"personal-ai-assistant/internal/gateway"
	"personal-ai-assistant/internal/store"
)

const (
	userID       = "local"
	channel      = "cli"
	systemPrompt = "Ты персональный ИИ-ассистент разработчика. Отвечай кратко и по делу."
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

	if _, err := st.AppendMessage(ctx, store.Message{
		SessionID: session.ID,
		Role:      "user",
		Content:   prompt,
	}); err != nil {
		return fmt.Errorf("save user message: %w", err)
	}

	history, err := st.ListMessages(ctx, session.ID, messageLimit)
	if err != nil {
		return fmt.Errorf("load conversation history: %w", err)
	}

	messages := make([]gateway.Message, 0, len(history)+1)
	messages = append(messages, gateway.Message{Role: "system", Content: systemPrompt})
	for _, stored := range history {
		msg := gateway.Message{
			Role:       stored.Role,
			Content:    stored.Content,
			ToolCallID: stored.ToolCallID,
		}
		if len(stored.ToolCalls) > 0 {
			if err := json.Unmarshal(stored.ToolCalls, &msg.ToolCalls); err != nil {
				return fmt.Errorf("decode stored tool calls for message %d: %w", stored.ID, err)
			}
		}
		messages = append(messages, msg)
	}

	client := gateway.NewClient(cfg.LiteLLMURL, cfg.LiteLLMMasterKey)
	resp, err := client.Chat(ctx, gateway.ChatRequest{
		Model:    cfg.DefaultModel,
		Messages: messages,
	})
	if err != nil {
		return fmt.Errorf("gateway call failed: %w", err)
	}

	msg := resp.Choices[0].Message
	var toolCalls json.RawMessage
	if len(msg.ToolCalls) > 0 {
		toolCalls, err = json.Marshal(msg.ToolCalls)
		if err != nil {
			return fmt.Errorf("encode assistant tool calls: %w", err)
		}
	}
	if _, err := st.AppendMessage(ctx, store.Message{
		SessionID:      session.ID,
		Role:           msg.Role,
		Content:        msg.Content,
		ToolCalls:      toolCalls,
		TokensEstimate: resp.Usage.CompletionTokens,
	}); err != nil {
		return fmt.Errorf("save assistant response: %w", err)
	}

	logger.Info("gateway call succeeded",
		"session_id", session.ID,
		"prompt_tokens", resp.Usage.PromptTokens,
		"completion_tokens", resp.Usage.CompletionTokens,
		"total_tokens", resp.Usage.TotalTokens,
	)
	fmt.Println("\nОтвет ассистента:\n" + msg.Content)
	return nil
}
