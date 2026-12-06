// Package reminders - напоминания пользователю по расписанию на основе очереди tasks.
// Инструмент create_reminder кладёт задачу kind=reminder в очередь; доставку выполняет
// поллер в процессе интерфейса-получателя (Telegram-бот шлёт сообщение, CLI показывает
// при запуске), поэтому фоновый воркер для напоминаний не нужен.
package reminders

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"personal-ai-assistant/internal/gateway"
	"personal-ai-assistant/internal/store"
	"personal-ai-assistant/internal/tools"
)

const (
	ToolName = "create_reminder"

	// Каналы доставки напоминаний (совпадают со значениями sessions.active_channel).
	ChannelTelegram = "telegram"
	ChannelCLI      = "cli"

	// maxHorizon ограничивает, насколько далеко можно планировать напоминание.
	maxHorizon = 365 * 24 * time.Hour
	// pastSlack допускает небольшое расхождение часов между машиной модели и хостом.
	pastSlack = 30 * time.Second
)

// Payload - содержимое задачи kind=reminder в tasks.payload.
type Payload struct {
	Text string `json:"text"`
	// ChatID - куда доставлять в Telegram; для CLI не задаётся.
	ChatID int64 `json:"chat_id,omitempty"`
}

// SessionContext описывает, откуда вызван инструмент: привязывает напоминание к сессии
// и каналу доставки. Точки входа подмешивают его в контекст хода через WithContext.
type SessionContext struct {
	SessionID string
	Channel   string
	ChatID    int64
}

type ctxKey struct{}

// WithContext возвращает контекст хода с информацией о сессии для инструментов.
func WithContext(ctx context.Context, sc SessionContext) context.Context {
	return context.WithValue(ctx, ctxKey{}, sc)
}

// FromContext достаёт информацию о сессии из контекста хода.
func FromContext(ctx context.Context) (SessionContext, bool) {
	sc, ok := ctx.Value(ctxKey{}).(SessionContext)
	return sc, ok
}

// Tool - инструмент create_reminder: планирует одноразовое напоминание.
type Tool struct {
	store *store.Store
}

var _ tools.Tool = (*Tool)(nil)

// NewTool создаёт инструмент планирования напоминаний.
func NewTool(st *store.Store) *Tool {
	return &Tool{store: st}
}

func (t *Tool) Name() string {
	return ToolName
}

func (t *Tool) Definition() gateway.ToolDefinition {
	return gateway.ToolDefinition{
		Type: "function",
		Function: gateway.FunctionDefinition{
			Name: ToolName,
			Description: "Schedule a one-time reminder for the user: the text will be delivered at the given time " +
				"through the current interface (a Telegram message, or shown in the CLI session). " +
				"First get the current local time with get_current_time, then compute remind_at.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"text": map[string]any{
						"type":        "string",
						"description": "Reminder text shown to the user",
					},
					"remind_at": map[string]any{
						"type":        "string",
						"description": "When to remind, RFC3339 with the user's local UTC offset, e.g. 2026-12-07T09:00:00+03:00",
					},
				},
				"required": []string{"text", "remind_at"},
			},
		},
	}
}

type toolArgs struct {
	Text     string `json:"text"`
	RemindAt string `json:"remind_at"`
}

func (t *Tool) Execute(ctx context.Context, raw json.RawMessage) (string, error) {
	sc, ok := FromContext(ctx)
	if !ok || strings.TrimSpace(sc.Channel) == "" {
		return "", fmt.Errorf("session context is not available: reminders can be scheduled only through the assistant interfaces")
	}

	var args toolArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return "", fmt.Errorf("parse arguments: %w", err)
	}
	args.Text = strings.TrimSpace(args.Text)
	if args.Text == "" {
		return "", fmt.Errorf("text is required")
	}

	when, err := parseRemindAt(args.RemindAt)
	if err != nil {
		return "", err
	}
	now := time.Now()
	if when.Before(now.Add(-pastSlack)) {
		return "", fmt.Errorf("remind_at %s is in the past (current local time: %s); recompute the time and retry",
			when.Format(time.RFC3339), now.Format(time.RFC3339))
	}
	if when.After(now.Add(maxHorizon)) {
		return "", fmt.Errorf("remind_at %s is more than a year ahead", when.Format(time.RFC3339))
	}

	payload, err := json.Marshal(Payload{Text: args.Text, ChatID: sc.ChatID})
	if err != nil {
		return "", fmt.Errorf("encode payload: %w", err)
	}

	if _, err := t.store.EnqueueTask(ctx, store.EnqueueTaskParams{
		SessionID:     sc.SessionID,
		SourceChannel: sc.Channel,
		Kind:          store.TaskKindReminder,
		Payload:       payload,
		RunAt:         when.UTC(),
	}); err != nil {
		return "", fmt.Errorf("enqueue reminder: %w", err)
	}

	return fmt.Sprintf("Напоминание запланировано на %s: %s", when.Local().Format("02.01.2006 15:04 (MST)"), args.Text), nil
}

// parseRemindAt разбирает время напоминания: RFC3339 (с зоной) или «YYYY-MM-DD HH:MM»
// в локальной зоне хоста.
func parseRemindAt(raw string) (time.Time, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}, fmt.Errorf("remind_at is required")
	}
	for _, layout := range []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02T15:04",
		"2006-01-02 15:04:05",
		"2006-01-02 15:04",
	} {
		if when, err := time.ParseInLocation(layout, s, time.Local); err == nil {
			return when, nil
		}
	}
	return time.Time{}, fmt.Errorf("remind_at %q must be RFC3339 with the local UTC offset, e.g. %s",
		raw, time.Now().Format(time.RFC3339))
}
