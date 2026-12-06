package telegram

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"personal-ai-assistant/internal/agent"
)

const (
	// defaultApprovalTimeout — сколько ждём нажатия кнопки, прежде чем отказать.
	defaultApprovalTimeout = 5 * time.Minute
	// pendingBuffer — размер буфера на каждый запрос разрешения.
	pendingBuffer = 1
)

var errApprovalTimeout = errors.New("подтверждение не получено вовремя")

// pendingApproval — запрос подтверждения, ожидающий нажатия кнопки.
type pendingApproval struct {
	id        string
	chatID    int64
	short     string // компактный вид инструмента для подписи кнопки
	messageID int64  // сообщение с кнопками; по нему сопоставляется текстовый reply
	decision  chan bool
	answered  bool
}

// ChannelApprover реализует agent.Approver через инлайн-кнопки Telegram.
// Approve блокируется до нажатия кнопки, отмены ctx или таймаута.
type ChannelApprover struct {
	client   *Client
	timeout  time.Duration
	logger   *slog.Logger
	renderer func(agent.ApprovalRequest) string

	mu      sync.Mutex
	pending map[string]*pendingApproval
}

// NewChannelApprover создаёт approver, который спрашивает подтверждение в чате.
func NewChannelApprover(client *Client, timeout time.Duration, logger *slog.Logger) *ChannelApprover {
	if timeout <= 0 {
		timeout = defaultApprovalTimeout
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &ChannelApprover{
		client:   client,
		timeout:  timeout,
		logger:   logger,
		renderer: defaultApprovalText,
		pending:  make(map[string]*pendingApproval),
	}
}

// Approve отправляет сообщение с кнопками «Разрешить / Отклонить» и ждёт решение.
// Любая ошибка отправки или отмена ctx трактуются как отказ.
func (a *ChannelApprover) Approve(ctx context.Context, req agent.ApprovalRequest) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}

	chatID := ChatIDFromContext(ctx)
	if chatID == 0 {
		return false, errors.New("approval: chat id is missing in context")
	}

	id, err := newApprovalID()
	if err != nil {
		return false, err
	}

	pa := &pendingApproval{
		id:       id,
		chatID:   chatID,
		short:    shortToolName(req.ToolName),
		decision: make(chan bool, pendingBuffer),
	}

	a.mu.Lock()
	a.pending[id] = pa
	a.mu.Unlock()

	defer func() {
		a.mu.Lock()
		delete(a.pending, id)
		a.mu.Unlock()
	}()

	text := a.renderer(req)
	markup := &InlineKeyboard{InlineKeyboard: [][]InlineButton{{
		{Text: "✅ Разрешить", CallbackData: callbackData(id, "allow")},
		{Text: "⛔ Отклонить", CallbackData: callbackData(id, "deny")},
	}}}

	messageID, err := a.client.SendMessage(ctx, SendMessageParams{
		ChatID:      chatID,
		Text:        text,
		ReplyMarkup: markup,
		ForceReply:  true,
	})
	if err != nil {
		a.logger.Warn("failed to send approval request", "chat_id", chatID, "err", err)
		return false, fmt.Errorf("send approval request: %w", err)
	}

	a.mu.Lock()
	pa.messageID = messageID
	a.mu.Unlock()

	timeout := time.NewTimer(a.timeout)
	defer timeout.Stop()

	select {
	case allowed := <-pa.decision:
		a.finishApprovalMessage(chatID, messageID, text, allowed)
		return allowed, nil
	case <-timeout.C:
		a.finishApprovalMessage(chatID, messageID, text+"\n\n⌛ Время ожидания истекло — изменение отклонено.", false)
		return false, errApprovalTimeout
	case <-ctx.Done():
		a.finishApprovalMessage(chatID, messageID, text+"\n\n✖️ Запрос отменён.", false)
		return false, ctx.Err()
	}
}

// finishApprovalMessage переписывает сообщение с кнопками, оставляя в нём итог решения.
func (a *ChannelApprover) finishApprovalMessage(chatID, messageID int64, text string, allowed bool) {
	if messageID == 0 {
		return
	}
	verdict := "\n\n⛔ Отклонено."
	if allowed {
		verdict = "\n\n✅ Разрешено."
	}
	// Ответ пользователя уже получен, поэтому используем независимый контекст:
	// отмена основного ctx не должна мешать финальному обновлению сообщения.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := a.client.EditMessageText(ctx, chatID, messageID, text+verdict, nil); err != nil {
		a.logger.Debug("failed to update approval message", "chat_id", chatID, "err", err)
	}
}

// HandleCallback разбирает нажатие кнопки. Возвращает текст-подтверждение для всплывающей подсказки
// и признак того, что запрос относился к нашему approver.
func (a *ChannelApprover) HandleCallback(ctx context.Context, cb CallbackQuery) (string, bool) {
	id, action, ok := parseCallbackData(cb.Data)
	if !ok {
		return "", false
	}

	a.mu.Lock()
	pa, exists := a.pending[id]
	if !exists {
		a.mu.Unlock()
		return "Запрос уже неактуален", true
	}
	if pa.answered {
		a.mu.Unlock()
		return "Решение уже принято", true
	}
	pa.answered = true
	a.mu.Unlock()

	allowed := action == "allow"
	// Буферизованный канал: отправка не блокируется, даже если Approve уже вышел по таймауту.
	pa.decision <- allowed

	if allowed {
		return "Разрешено", true
	}
	return "Отклонено", true
}

// PendingCount возвращает число запросов, ожидающих решения. Используется в тестах и логах.
func (a *ChannelApprover) PendingCount() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.pending)
}

// PendingFor возвращает число необработанных запросов в чате. Если их нет,
// текстовый ответ «да»/«нет» уходит агенту как обычное сообщение.
func (a *ChannelApprover) PendingFor(chatID int64) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	count := 0
	for _, pa := range a.pending {
		if pa.chatID == chatID && !pa.answered {
			count++
		}
	}
	return count
}

// ResolveLatest применяет текстовое решение к самому свежему запросу чата.
func (a *ChannelApprover) ResolveLatest(chatID int64, allowed bool) (string, bool) {
	a.mu.Lock()
	var target *pendingApproval
	for _, pa := range a.pending {
		if pa.chatID != chatID || pa.answered {
			continue
		}
		if target == nil || pa.id > target.id {
			target = pa
		}
	}
	a.mu.Unlock()
	if target == nil {
		return "Активных запросов на подтверждение нет", false
	}
	return a.resolve(target, allowed)
}

// ResolveByReply применяет решение, если пользователь ответил (reply) на сообщение с кнопками.
// Если ответ пришёл на другое сообщение, возвращает false и ничего не меняет.
func (a *ChannelApprover) ResolveByReply(chatID, replyToMessageID int64, allowed bool) (string, bool) {
	a.mu.Lock()
	var target *pendingApproval
	for _, pa := range a.pending {
		if pa.chatID == chatID && !pa.answered && pa.messageID != 0 && pa.messageID == replyToMessageID {
			target = pa
			break
		}
	}
	a.mu.Unlock()
	if target == nil {
		return "", false
	}
	return a.resolve(target, allowed)
}

// resolve фиксирует решение по конкретному запросу.
func (a *ChannelApprover) resolve(pa *pendingApproval, allowed bool) (string, bool) {
	a.mu.Lock()
	if pa.answered {
		a.mu.Unlock()
		return "Решение уже принято", false
	}
	pa.answered = true
	a.mu.Unlock()

	// Буферизованный канал: отправка не блокируется, даже если Approve уже вышел по таймауту.
	pa.decision <- allowed
	if allowed {
		return "Разрешено", true
	}
	return "Отклонено", true
}

// parseApprovalReply распознаёт текстовый ответ на запрос подтверждения.
func parseApprovalReply(text string) (allowed bool, ok bool) {
	switch strings.ToLower(strings.TrimSpace(text)) {
	case "да", "yes", "y", "ок", "ok", "разрешить", "разрешаю", "allow", "/yes", "/allow", "/ok":
		return true, true
	case "нет", "no", "n", "отклонить", "отклоняю", "deny", "cancel", "отмена", "/no", "/deny", "/cancel":
		return false, true
	default:
		return false, false
	}
}

// defaultApprovalText подробно показывает, что именно агент собирается выполнить.
func defaultApprovalText(req agent.ApprovalRequest) string {
	var b strings.Builder
	b.WriteString("⚠️ Агент просит подтверждение\n")
	b.WriteString("Инструмент: ")
	b.WriteString(req.ToolName)
	b.WriteString("\n\n")
	b.WriteString(truncateRunes(req.Summary(), 3000))
	return b.String()
}

// shortToolName готовит компактную подпись для кнопок и логов.
func shortToolName(name string) string {
	if name == "" {
		return "инструмент"
	}
	return name
}

func callbackData(id, action string) string {
	return "appr:" + id + ":" + action
}

func parseCallbackData(data string) (id, action string, ok bool) {
	rest, found := strings.CutPrefix(data, "appr:")
	if !found {
		return "", "", false
	}
	id, action, found = strings.Cut(rest, ":")
	if !found || id == "" {
		return "", "", false
	}
	if action != "allow" && action != "deny" {
		return "", "", false
	}
	return id, action, true
}

func newApprovalID() (string, error) {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate approval id: %w", err)
	}
	return hex.EncodeToString(buf), nil
}

// ключ контекста для передачи chat id в approver.
type chatIDKey struct{}

// WithChatID кладёт в контекст чат, в котором идёт ход; approver привяжет кнопки к нему.
func WithChatID(ctx context.Context, chatID int64) context.Context {
	return context.WithValue(ctx, chatIDKey{}, chatID)
}

// ChatIDFromContext достаёт chat id, добавленный WithChatID. Если его нет, вернётся 0.
func ChatIDFromContext(ctx context.Context) int64 {
	id, _ := ctx.Value(chatIDKey{}).(int64)
	return id
}
