package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"personal-ai-assistant/internal/gateway"
	"personal-ai-assistant/internal/memory"
	"personal-ai-assistant/internal/store"
	"personal-ai-assistant/internal/tools"
)

type Config struct {
	Model         string
	SystemPrompt  string
	MaxSteps      int
	HistoryLimit  int
	StepTimeout   time.Duration
	ToolTimeout   time.Duration
	RecallTimeout time.Duration
	Summary       SummaryConfig
	Approver      Approver
}

func (c Config) withDefaults() Config {
	if c.MaxSteps <= 0 {
		c.MaxSteps = 12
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
	if c.RecallTimeout <= 0 {
		c.RecallTimeout = 10 * time.Second
	}
	c.Summary = c.Summary.withDefaults()
	if c.SystemPrompt == "" {
		c.SystemPrompt = "Ты персональный ИИ-ассистент разработчика. Используй доступные инструменты, когда нужны фактические данные или действия."
	}
	return c
}

type Runner struct {
	cfg      Config
	store    *store.Store
	gateway  *gateway.Client
	tools    *tools.Registry
	recaller Recaller
	approver Approver
	logger   *slog.Logger
}

// NewRunner собирает цикл. recaller может быть nil - тогда поиск воспоминаний отключён.
func NewRunner(cfg Config, st *store.Store, gw *gateway.Client, registry *tools.Registry, recaller Recaller, logger *slog.Logger) *Runner {
	if logger == nil {
		logger = slog.Default()
	}
	return &Runner{
		cfg:      cfg.withDefaults(),
		store:    st,
		gateway:  gw,
		tools:    registry,
		recaller: recaller,
		approver: cfg.Approver,
		logger:   logger,
	}
}

// Recaller находит воспоминания пользователя, релевантные запросу.
type Recaller interface {
	Recall(ctx context.Context, userID, query string) ([]store.Memory, error)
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

	sess, err := r.store.GetSession(ctx, sessionID)
	if err != nil {
		return TurnResult{}, fmt.Errorf("get session: %w", err)
	}

	if _, err := r.store.AppendMessage(ctx, store.Message{
		SessionID: sessionID,
		Role:      "user",
		Content:   userInput,
	}); err != nil {
		return TurnResult{}, fmt.Errorf("append user message: %w", err)
	}

	// Саммари и воспоминания собираются в системный промпт на каждый ход и не записываются в messages,
	// иначе они останутся в истории и будут уходить модели в каждом следующем ходе.
	systemPrompt := appendSection(AppendSummary(r.cfg.SystemPrompt, sess.Summary), r.recallMemories(ctx, sess, userInput))

	toolDefs := r.tools.Definitions()
	var totalTokens int
	var toolCallsCount int

	for step := 1; step <= r.cfg.MaxSteps; step++ {
		history, err := r.store.ListMessagesAfter(ctx, sessionID, sess.SummaryCutoffID)
		if err != nil {
			return TurnResult{}, fmt.Errorf("list history (step %d): %w", step, err)
		}
		history = trimHistory(history, r.cfg.HistoryLimit)

		reqMessages, err := buildGatewayMessages(systemPrompt, history)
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
			denied, err := authorizeToolCall(ctx, r.approver, r.tools, call)
			if err != nil {
				cancelTool()
				return TurnResult{}, fmt.Errorf("approve tool call (step %d, call %s): %w", step, call.ID, err)
			}

			output := denied
			if output == "" {
				output = executeToolCall(toolCtx, r.tools, call)
			} else {
				r.logger.Warn("tool call denied by user",
					"session_id", sessionID,
					"step", step,
					"tool", call.Function.Name,
					"tool_call_id", call.ID,
				)
			}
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

// recallMemories возвращает секцию системного промпта с воспоминаниями, релевантными запросу.
// Ошибка поиска не прерывает ход: возвращается пустая секция.
func (r *Runner) recallMemories(ctx context.Context, sess store.Session, query string) string {
	if r.recaller == nil {
		return ""
	}

	recallCtx, cancel := context.WithTimeout(ctx, r.cfg.RecallTimeout)
	memories, err := r.recaller.Recall(recallCtx, sess.UserID, query)
	cancel()
	if err != nil {
		r.logger.Warn("memory recall failed", "session_id", sess.ID, "err", err)
		return ""
	}
	return memory.FormatContext(memories)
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
	return repairToolResults(reqMessages), nil
}

// missingToolResult - ответ на вызов инструмента, результат которого не сохранился.
const missingToolResult = `{"error":"tool result unavailable: the previous turn was interrupted"}`

// repairToolResults приводит историю к протоколу шлюза: за сообщением ассистента с tool_calls
// должны идти tool-сообщения с ответом на каждый вызов. Если ход оборвался (упала вставка
// результата, ошибка подтверждения), в истории остаётся вызов без ответа, и шлюз отклоняет
// все следующие запросы сессии. Таким вызовам подставляется ответ об ошибке, а ответы
// на вызовы, которых нет в сообщении, отбрасываются.
func repairToolResults(messages []gateway.Message) []gateway.Message {
	repaired := make([]gateway.Message, 0, len(messages))
	for i := 0; i < len(messages); i++ {
		repaired = append(repaired, messages[i])
		calls := messages[i].ToolCalls
		if messages[i].Role != "assistant" || len(calls) == 0 {
			continue
		}

		pending := make(map[string]struct{}, len(calls))
		for _, call := range calls {
			pending[call.ID] = struct{}{}
		}
		for i+1 < len(messages) && messages[i+1].Role == "tool" {
			i++
			if _, ok := pending[messages[i].ToolCallID]; !ok {
				continue
			}
			delete(pending, messages[i].ToolCallID)
			repaired = append(repaired, messages[i])
		}
		for _, call := range calls {
			if _, ok := pending[call.ID]; ok {
				repaired = append(repaired, gateway.Message{Role: "tool", ToolCallID: call.ID, Content: missingToolResult})
			}
		}
	}
	return repaired
}
