package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"personal-ai-assistant/internal/gateway"
	"personal-ai-assistant/internal/store"
	"personal-ai-assistant/internal/tools"
)

type Config struct {
	Model        string
	SystemPrompt string
	MaxSteps     int
	HistoryLimit int
	StepTimeout  time.Duration
	ToolTimeout  time.Duration
}

func (c Config) withDefaults() Config {
	if c.MaxSteps <= 0 {
		c.MaxSteps = 6
	}
	if c.HistoryLimit <= 0 {
		c.HistoryLimit = 50
	}
	if c.StepTimeout <= 0 {
		c.StepTimeout = 60 * time.Second
	}
	if c.ToolTimeout <= 0 {
		c.ToolTimeout = 15 * time.Second
	}
	if c.SystemPrompt == "" {
		c.SystemPrompt = "Ты персональный ИИ-ассистент разработчика. Используй доступные инструменты, когда нужны фактические данные или действия."
	}
	return c
}

type Runner struct {
	cfg     Config
	store   *store.Store
	gateway *gateway.Client
	tools   *tools.Registry
	logger  *slog.Logger
}

func NewRunner(cfg Config, st *store.Store, gw *gateway.Client, registry *tools.Registry, logger *slog.Logger) *Runner {
	if logger == nil {
		logger = slog.Default()
	}
	return &Runner{
		cfg:     cfg.withDefaults(),
		store:   st,
		gateway: gw,
		tools:   registry,
		logger:  logger,
	}
}

type TurnResult struct {
	Reply          string
	Steps          int
	ToolCallsCount int
	TotalTokens    int
}

func (r *Runner) RunTurn(ctx context.Context, sessionID, userInput string) (TurnResult, error) {
	if sessionID == "" {
		return TurnResult{}, errors.New("sessionID is required")
	}
	if userInput == "" {
		return TurnResult{}, errors.New("userInput is required")
	}

	if _, err := r.store.AppendMessage(ctx, store.Message{
		SessionID: sessionID,
		Role:      "user",
		Content:   userInput,
	}); err != nil {
		return TurnResult{}, fmt.Errorf("append user message: %w", err)
	}

	toolDefs := r.tools.Definitions()
	var totalTokens int
	var toolCallsCount int

	for step := 1; step <= r.cfg.MaxSteps; step++ {
		history, err := r.store.ListMessages(ctx, sessionID, r.cfg.HistoryLimit)
		if err != nil {
			return TurnResult{}, fmt.Errorf("list history (step %d): %w", step, err)
		}

		reqMessages, err := buildGatewayMessages(r.cfg.SystemPrompt, history)
		if err != nil {
			return TurnResult{}, fmt.Errorf("build messages (step %d): %w", step, err)
		}

		stepCtx, cancel := context.WithTimeout(ctx, r.cfg.StepTimeout)
		resp, err := r.gateway.Chat(stepCtx, gateway.ChatRequest{
			Model:    r.cfg.Model,
			Messages: reqMessages,
			Tools:    toolDefs,
		})
		cancel()
		if err != nil {
			return TurnResult{}, fmt.Errorf("gateway chat (step %d): %w", step, err)
		}

		totalTokens += resp.Usage.TotalTokens
		assistantMsg := resp.Choices[0].Message

		var rawToolCalls json.RawMessage
		if len(assistantMsg.ToolCalls) > 0 {
			rawToolCalls, err = json.Marshal(assistantMsg.ToolCalls)
			if err != nil {
				return TurnResult{}, fmt.Errorf("marshal assistant tool calls (step %d): %w", step, err)
			}
		}

		role := assistantMsg.Role
		if role == "" {
			role = "assistant"
		}

		if _, err := r.store.AppendMessage(ctx, store.Message{
			SessionID:      sessionID,
			Role:           role,
			Content:        assistantMsg.Content,
			ToolCalls:      rawToolCalls,
			TokensEstimate: resp.Usage.CompletionTokens,
		}); err != nil {
			return TurnResult{}, fmt.Errorf("append assistant message (step %d): %w", step, err)
		}

		if len(assistantMsg.ToolCalls) == 0 {
			r.logger.Info("agent turn completed",
				"session_id", sessionID,
				"steps", step,
				"tool_calls", toolCallsCount,
				"total_tokens", totalTokens,
			)
			return TurnResult{
				Reply:          assistantMsg.Content,
				Steps:          step,
				ToolCallsCount: toolCallsCount,
				TotalTokens:    totalTokens,
			}, nil
		}

		for _, call := range assistantMsg.ToolCalls {
			toolCallsCount++
			r.logger.Info("executing tool",
				"session_id", sessionID,
				"step", step,
				"tool", call.Function.Name,
				"tool_call_id", call.ID,
			)

			toolCtx, cancelTool := context.WithTimeout(ctx, r.cfg.ToolTimeout)
			output := executeToolCall(toolCtx, r.tools, call)
			cancelTool()

			if _, err := r.store.AppendMessage(ctx, store.Message{
				SessionID:  sessionID,
				Role:       "tool",
				Content:    output,
				ToolCallID: call.ID,
			}); err != nil {
				return TurnResult{}, fmt.Errorf("append tool result (step %d, call %s): %w", step, call.ID, err)
			}
		}
	}

	return TurnResult{}, fmt.Errorf("agent loop exceeded max steps (%d)", r.cfg.MaxSteps)
}

func buildGatewayMessages(systemPrompt string, history []store.Message) ([]gateway.Message, error) {
	reqMessages := make([]gateway.Message, 0, len(history)+1)
	if systemPrompt != "" {
		reqMessages = append(reqMessages, gateway.Message{
			Role:    "system",
			Content: systemPrompt,
		})
	}
	for _, stored := range history {
		msg := gateway.Message{
			Role:       stored.Role,
			Content:    stored.Content,
			ToolCallID: stored.ToolCallID,
		}
		if len(stored.ToolCalls) > 0 {
			if err := json.Unmarshal(stored.ToolCalls, &msg.ToolCalls); err != nil {
				return nil, fmt.Errorf("decode stored tool calls for message %d: %w", stored.ID, err)
			}
		}
		reqMessages = append(reqMessages, msg)
	}
	return reqMessages, nil
}
