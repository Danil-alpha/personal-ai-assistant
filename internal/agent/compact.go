package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"personal-ai-assistant/internal/gateway"
	"personal-ai-assistant/internal/store"
)

// SummaryConfig управляет сжатием истории сессии в саммари.
type SummaryConfig struct {
	Enabled       bool
	AfterMessages int // сжатие запускается, когда после саммари накопилось больше сообщений
	KeepRecent    int // сколько последних сообщений остаются в истории несжатыми
	MaxChars      int // предел длины саммари в символах
}

func (c SummaryConfig) withDefaults() SummaryConfig {
	if c.AfterMessages <= 0 {
		c.AfterMessages = 30
	}
	if c.KeepRecent <= 0 {
		c.KeepRecent = 10
	}
	if c.KeepRecent >= c.AfterMessages {
		c.KeepRecent = c.AfterMessages / 2
	}
	if c.MaxChars <= 0 {
		c.MaxChars = 2000
	}
	return c
}

const (
	// summaryMessageMaxChars ограничивает одно сообщение во входе сжатия, чтобы запрос не рос без предела.
	summaryMessageMaxChars = 4000

	summarizePrompt = "Ты сжимаешь историю диалога пользователя с ИИ-ассистентом разработчика. " +
		"Объедини предыдущее саммари с новыми сообщениями в одно саммари на языке диалога: сохрани факты, решения, " +
		"договорённости, предпочтения и незакрытые вопросы. Не добавляй ничего от себя и не обращайся к собеседнику. " +
		"Уложись в %d символов."
)

// CompactHistory сжимает старую часть истории сессии в саммари, когда после него накопилось
// больше Summary.AfterMessages сообщений. Вызывается после хода: ошибка сжатия не критична,
// история остаётся несжатой до следующей попытки.
func (r *Runner) CompactHistory(ctx context.Context, sessionID string) {
	if !r.cfg.Summary.Enabled {
		return
	}

	skip := func(err error) {
		r.logger.Warn("history compaction skipped", "session_id", sessionID, "err", err)
	}
	sess, err := r.store.GetSession(ctx, sessionID)
	if err != nil {
		skip(err)
		return
	}
	messages, err := r.store.ListMessagesAfter(ctx, sessionID, sess.SummaryCutoffID)
	if err != nil {
		skip(err)
		return
	}
	if len(messages) <= r.cfg.Summary.AfterMessages {
		return
	}

	// Окно истории начинается с сообщения пользователя: иначе результаты инструментов
	// останутся без вызвавшего их сообщения ассистента, и шлюз отклонит запрос.
	keepFrom := len(messages) - r.cfg.Summary.KeepRecent
	for keepFrom > 0 && messages[keepFrom].Role != "user" {
		keepFrom--
	}
	older := messages[:keepFrom]
	if len(older) == 0 {
		return
	}

	summary, err := r.summarize(ctx, sess.Summary, older)
	if err != nil {
		r.logger.Warn("history compaction failed", "session_id", sessionID, "err", err)
		return
	}
	if err := r.store.UpdateSessionSummary(ctx, sessionID, summary, older[len(older)-1].ID); err != nil {
		r.logger.Warn("history compaction failed", "session_id", sessionID, "err", err)
		return
	}
	r.logger.Info("history compacted",
		"session_id", sessionID,
		"compacted", len(older),
		"kept_recent", len(messages)-len(older),
		"summary_chars", utf8.RuneCountInString(summary),
	)
}

// summarize сворачивает сообщения в саммари с учётом предыдущего. Используется основная модель цикла.
func (r *Runner) summarize(ctx context.Context, previous string, messages []store.Message) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, r.cfg.StepTimeout)
	defer cancel()

	resp, err := r.gateway.Chat(ctx, gateway.ChatRequest{
		Model: r.cfg.Model,
		Messages: []gateway.Message{
			{Role: "system", Content: fmt.Sprintf(summarizePrompt, r.cfg.Summary.MaxChars)},
			{Role: "user", Content: renderSummaryInput(previous, messages)},
		},
	})
	if err != nil {
		return "", fmt.Errorf("gateway chat (summarize): %w", err)
	}

	summary := strings.TrimSpace(resp.Choices[0].Message.Content)
	if summary == "" {
		return "", errors.New("empty summary from gateway")
	}
	return truncateRunes(summary, r.cfg.Summary.MaxChars), nil
}

// renderSummaryInput приводит сообщения к тексту для сжатия. Сообщения инструментов пропускаются:
// их результаты велики по объёму, а суть обычно повторяется в следующем ответе ассистента.
func renderSummaryInput(previous string, messages []store.Message) string {
	var b strings.Builder
	if prev := strings.TrimSpace(previous); prev != "" {
		b.WriteString("Предыдущее саммари:\n")
		b.WriteString(prev)
		b.WriteString("\n\n")
	}
	b.WriteString("Новые сообщения:\n")
	for _, m := range messages {
		content := strings.TrimSpace(m.Content)
		if m.Role == "tool" || content == "" {
			continue
		}
		fmt.Fprintf(&b, "[%s] %s\n", m.Role, truncateRunes(content, summaryMessageMaxChars))
	}
	return b.String()
}

// trimHistory обрезает историю до limit последних сообщений так, чтобы она не начиналась
// с результатов инструментов: без вызвавшего их сообщения ассистента шлюз отклоняет запрос.
func trimHistory(messages []store.Message, limit int) []store.Message {
	if len(messages) > limit {
		messages = messages[len(messages)-limit:]
	}
	for len(messages) > 0 && messages[0].Role == "tool" {
		messages = messages[1:]
	}
	return messages
}

func truncateRunes(value string, max int) string {
	if utf8.RuneCountInString(value) <= max {
		return value
	}
	runes := []rune(value)
	return string(runes[:max]) + "…"
}
