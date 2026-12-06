package reminders

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"personal-ai-assistant/internal/store"
)

const (
	// DefaultInterval — как часто поллер проверяет дозревшие напоминания.
	DefaultInterval = 30 * time.Second
	pollBatch       = 10
	// retryDelay — пауза перед повторной попыткой доставки при сбое.
	retryDelay = time.Minute
	// maxRetryAge — как долго с момента создания задача может повторяться, потом помечается failed.
	maxRetryAge = 24 * time.Hour
	// notifyTimeout ограничивает одну попытку доставки.
	notifyTimeout = 30 * time.Second
)

// Notifier доставляет текст напоминания пользователю в конкретном интерфейсе.
type Notifier interface {
	Notify(ctx context.Context, chatID int64, text string) error
}

// NotifierFunc адаптирует функцию к Notifier.
type NotifierFunc func(ctx context.Context, chatID int64, text string) error

// Notify реализует Notifier.
func (f NotifierFunc) Notify(ctx context.Context, chatID int64, text string) error {
	return f(ctx, chatID, text)
}

// ClaimStore — часть store.Store, нужная поллеру; интерфейс для подмены в тестах.
type ClaimStore interface {
	ClaimDueReminders(ctx context.Context, sourceChannel string, limit int) ([]store.Task, error)
	MarkTaskDone(ctx context.Context, taskID int64) error
	MarkTaskFailed(ctx context.Context, taskID int64) error
	RescheduleTask(ctx context.Context, taskID int64, runAt time.Time) error
}

// Poller забирает дозревшие напоминания из очереди tasks и доставляет их нотификатору.
// Он живёт в процессе интерфейса-получателя (например, Telegram-бота), поэтому напоминания
// не зависят от того, запущен ли фоновый воркер.
type Poller struct {
	store    ClaimStore
	notifier Notifier
	channel  string
	interval time.Duration
	logger   *slog.Logger
}

// NewPoller создаёт поллер напоминаний канала channel.
func NewPoller(st ClaimStore, notifier Notifier, channel string, logger *slog.Logger) *Poller {
	if logger == nil {
		logger = slog.Default()
	}
	return &Poller{
		store:    st,
		notifier: notifier,
		channel:  channel,
		interval: DefaultInterval,
		logger:   logger,
	}
}

// Run доставляет напоминания до отмены ctx: первый проход сразу, далее по тикеру.
func (p *Poller) Run(ctx context.Context) {
	p.logger.Info("reminder poller started", "channel", p.channel, "interval", p.interval)
	p.pollOnce(ctx)

	ticker := time.NewTicker(p.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			p.logger.Info("reminder poller stopped")
			return
		case <-ticker.C:
			p.pollOnce(ctx)
		}
	}
}

func (p *Poller) pollOnce(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	tasks, err := p.store.ClaimDueReminders(ctx, p.channel, pollBatch)
	if err != nil {
		if ctx.Err() == nil {
			p.logger.Warn("claim due reminders failed", "err", err)
		}
		return
	}
	for _, t := range tasks {
		p.deliver(ctx, t)
	}
}

func (p *Poller) deliver(ctx context.Context, t store.Task) {
	var pl Payload
	if err := json.Unmarshal(t.Payload, &pl); err != nil {
		p.logger.Warn("reminder payload is broken", "task_id", t.ID, "err", err)
		p.markFailed(ctx, t.ID)
		return
	}
	if pl.ChatID == 0 {
		p.logger.Warn("reminder has no chat id", "task_id", t.ID)
		p.markFailed(ctx, t.ID)
		return
	}

	notifyCtx, cancel := context.WithTimeout(ctx, notifyTimeout)
	defer cancel()
	if err := p.notifier.Notify(notifyCtx, pl.ChatID, deliveryText(t, pl)); err != nil {
		if ctx.Err() != nil {
			return
		}
		// Сетевой сбой не должен терять напоминание: повторяем, пока задача не состарится.
		if time.Since(t.CreatedAt) > maxRetryAge {
			p.logger.Warn("reminder delivery failed for good", "task_id", t.ID, "err", err)
			p.markFailed(ctx, t.ID)
			return
		}
		next := time.Now().Add(retryDelay)
		if reschedErr := p.store.RescheduleTask(context.WithoutCancel(ctx), t.ID, next); reschedErr != nil {
			p.logger.Error("reminder reschedule failed", "task_id", t.ID, "err", reschedErr)
			p.markFailed(ctx, t.ID)
			return
		}
		p.logger.Warn("reminder delivery failed, will retry", "task_id", t.ID, "retry_at", next, "err", err)
		return
	}

	if err := p.store.MarkTaskDone(context.WithoutCancel(ctx), t.ID); err != nil {
		p.logger.Error("mark reminder done failed", "task_id", t.ID, "err", err)
		return
	}
	p.logger.Info("reminder delivered", "task_id", t.ID, "chat_id", pl.ChatID)
}

func (p *Poller) markFailed(ctx context.Context, taskID int64) {
	if err := p.store.MarkTaskFailed(context.WithoutCancel(ctx), taskID); err != nil {
		p.logger.Error("mark reminder failed", "task_id", taskID, "err", err)
	}
}

// deliveryText собирает текст сообщения напоминания с пометкой об опоздании.
func deliveryText(t store.Task, pl Payload) string {
	var b strings.Builder
	b.WriteString("⏰ Напоминание")
	if late := time.Since(t.RunAt); late > time.Minute {
		fmt.Fprintf(&b, " (с опозданием %s)", humanizeDuration(late))
	}
	b.WriteString(": ")
	b.WriteString(strings.TrimSpace(pl.Text))
	return b.String()
}

func humanizeDuration(d time.Duration) string {
	d = d.Round(time.Minute)
	hours := int(d.Hours())
	minutes := int(d.Minutes()) % 60
	switch {
	case hours > 0 && minutes > 0:
		return fmt.Sprintf("%d ч %d мин", hours, minutes)
	case hours > 0:
		return fmt.Sprintf("%d ч", hours)
	default:
		if minutes < 1 {
			minutes = 1
		}
		return fmt.Sprintf("%d мин", minutes)
	}
}
