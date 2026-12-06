package telegram

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	"personal-ai-assistant/internal/agent"
	"personal-ai-assistant/internal/reminders"
	"personal-ai-assistant/internal/store"
)

const (
	// channelName - значение sessions.active_channel для сессий бота.
	channelName = "telegram"
	// pollTimeout - длительность long polling одного getUpdates.
	pollTimeout = 30 * time.Second
	// minRetryDelay и maxRetryDelay - границы экспоненциальной паузы при сбоях сети.
	minRetryDelay = time.Second
	maxRetryDelay = 30 * time.Second
)

// Bot связывает Telegram с агентом: принимает сообщения, ведёт сессии и отправляет ответы.
type Bot struct {
	client   *Client
	runner   *agent.Runner
	store    *store.Store
	approver *ChannelApprover
	allowed  map[int64]struct{}
	logger   *slog.Logger

	// turnMu сериализует ходы внутри одного чата: два параллельных RunTurn
	// в одной сессии перемешали бы историю сообщений.
	turnMu sync.Mutex
	turns  map[int64]*sync.Mutex
}

// Options - параметры создания бота.
type Options struct {
	Client   *Client
	Runner   *agent.Runner
	Store    *store.Store
	Approver *ChannelApprover
	// AllowedUserIDs ограничивает доступ; пустой список означает «разрешено всем».
	AllowedUserIDs []string
	Logger         *slog.Logger
}

// New создаёт бота.
func New(opts Options) (*Bot, error) {
	if opts.Client == nil {
		return nil, errors.New("telegram bot: client is required")
	}
	if opts.Runner == nil {
		return nil, errors.New("telegram bot: runner is required")
	}
	if opts.Store == nil {
		return nil, errors.New("telegram bot: store is required")
	}
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}

	allowed := make(map[int64]struct{}, len(opts.AllowedUserIDs))
	for _, raw := range opts.AllowedUserIDs {
		id, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
		if err != nil {
			return nil, fmt.Errorf("telegram bot: invalid allowed user id %q: %w", raw, err)
		}
		allowed[id] = struct{}{}
	}

	approver := opts.Approver
	if approver == nil {
		approver = NewChannelApprover(opts.Client, 0, logger)
	}

	return &Bot{
		client:   opts.Client,
		runner:   opts.Runner,
		store:    opts.Store,
		approver: approver,
		allowed:  allowed,
		logger:   logger,
		turns:    make(map[int64]*sync.Mutex),
	}, nil
}

// Run запускает цикл обработки обновлений и работает до отмены ctx.
func (b *Bot) Run(ctx context.Context) error {
	b.logger.Info("telegram bot started", "allowed_users", len(b.allowed))

	var offset int64
	delay := minRetryDelay
	for {
		if ctx.Err() != nil {
			b.logger.Info("telegram bot stopped")
			return nil
		}

		updates, err := b.client.GetUpdates(ctx, offset, pollTimeout)
		if err != nil {
			if ctx.Err() != nil {
				b.logger.Info("telegram bot stopped")
				return nil
			}
			delay = b.handlePollError(ctx, err, delay)
			continue
		}
		delay = minRetryDelay

		for _, upd := range updates {
			if upd.UpdateID >= offset {
				offset = upd.UpdateID + 1
			}
			// Обработка синхронная: Telegram не пришлёт следующий апдейт,
			// пока offset не сдвинут, а пользователь ждёт ответа в своём чате.
			b.handleUpdate(ctx, upd)
		}
	}
}

// handlePollError выдерживает паузу перед повтором и возвращает следующую задержку.
// При ошибке 409 (второй экземпляр бота) ждём дольше, чтобы не спамить API.
func (b *Bot) handlePollError(ctx context.Context, err error, delay time.Duration) time.Duration {
	var apiErr *APIError
	if asAPIError(err, &apiErr) && apiErr.RetryAfter > 0 {
		delay = time.Duration(apiErr.RetryAfter) * time.Second
	}
	b.logger.Warn("telegram getUpdates failed", "err", err, "retry_in", delay)

	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	}

	if next := delay * 2; next < maxRetryDelay {
		return next
	}
	return maxRetryDelay
}

// handleUpdate маршрутизирует одно обновление.
func (b *Bot) handleUpdate(ctx context.Context, upd Update) {
	if upd.CallbackQuery != nil {
		b.handleCallback(ctx, *upd.CallbackQuery)
		return
	}
	if upd.Message != nil {
		b.handleMessage(ctx, *upd.Message)
	}
}

// AuthorizeCallback проверяет, что кнопку нажал пользователь из белого списка.
// Возвращает текст-подсказку, если доступа нет, и признак «можно обрабатывать».
func (b *Bot) AuthorizeCallback(cb CallbackQuery) (string, bool) {
	var chatID int64
	if cb.Message != nil {
		chatID = cb.Message.Chat.ID
	}
	if b.isAllowed(chatID, &cb.From) {
		return "", true
	}
	who := strconv.FormatInt(chatID, 10)
	if chatID == 0 {
		who = "без чата"
	}
	b.logger.Warn("callback from unauthorized user", "chat_id", chatID, "user_id", cb.From.ID)
	return "Доступ запрещён. Ваш chat id: " + who, false
}

// handleCallback обрабатывает нажатие инлайн-кнопки. Доступ проверяется до того,
// как approver снимет ожидающий запрос, иначе чужое нажатие могло бы его «съесть».
func (b *Bot) handleCallback(ctx context.Context, cb CallbackQuery) {
	callbackCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()

	if note, ok := b.AuthorizeCallback(cb); !ok {
		if err := b.client.AnswerCallbackQuery(callbackCtx, cb.ID, note); err != nil {
			b.logger.Debug("failed to answer callback query", "err", err)
		}
		return
	}

	note, ours := b.approver.HandleCallback(callbackCtx, cb)
	if !ours {
		return
	}
	if err := b.client.AnswerCallbackQuery(callbackCtx, cb.ID, note); err != nil {
		b.logger.Debug("failed to answer callback query", "err", err)
	}
}

// resolveApprovalByText разбирает текстовый ответ на висящий запрос подтверждения.
// Возвращает true, если сообщение было ответом на подтверждение и агенту его отдавать не нужно.
func (b *Bot) resolveApprovalByText(ctx context.Context, chatID int64, msg Message) bool {
	if b.approver.PendingFor(chatID) == 0 {
		return false
	}

	allowed, ok := parseApprovalReply(msg.Text)
	if !ok {
		return false
	}

	// /yes и /no - явные команды: решение принимаем даже без reply на сообщение с кнопками.
	isCommand := strings.HasPrefix(strings.TrimSpace(msg.Text), "/")

	var note string
	switch {
	case isCommand:
		note, _ = b.approver.ResolveLatest(chatID, allowed)
	case msg.ReplyTo != nil:
		var found bool
		note, found = b.approver.ResolveByReply(chatID, msg.ReplyTo.MessageID, allowed)
		if !found {
			return false
		}
	default:
		note, _ = b.approver.ResolveLatest(chatID, allowed)
	}

	replyCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	if _, err := b.client.SendMessage(replyCtx, SendMessageParams{ChatID: chatID, Text: note}); err != nil {
		b.logger.Warn("failed to send approval ack", "chat_id", chatID, "err", err)
	}
	return true
}

func (b *Bot) handleMessage(ctx context.Context, msg Message) {
	if msg.From != nil && msg.From.IsBot {
		return
	}
	chatID := msg.Chat.ID
	if !b.isAllowed(chatID, msg.From) {
		b.logger.Warn("message from unauthorized chat", "chat_id", chatID, "username", username(msg.From))
		replyCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		defer cancel()
		_, _ = b.client.SendMessage(replyCtx, SendMessageParams{
			ChatID: chatID,
			Text:   "Доступ к этому боту ограничен. Передайте администратору свой chat id: " + strconv.FormatInt(chatID, 10),
		})
		return
	}

	text := strings.TrimSpace(msg.Text)
	if text == "" {
		return
	}

	// Текстовый ответ на запрос подтверждения («да»/«нет») работает так же, как кнопки:
	// это спасение для случаев, когда кнопки не отрисовываются или их нажатие не доходит.
	if handled := b.resolveApprovalByText(ctx, chatID, msg); handled {
		return
	}

	if handled := b.handleCommand(ctx, chatID, text); handled {
		return
	}

	b.runTurn(ctx, chatID, text)
}

// isAllowed проверяет белый список по chat id и по id пользователя.
func (b *Bot) isAllowed(chatID int64, from *User) bool {
	if len(b.allowed) == 0 {
		return true
	}
	if _, ok := b.allowed[chatID]; ok {
		return true
	}
	if from != nil {
		_, ok := b.allowed[from.ID]
		return ok
	}
	return false
}

// handleCommand обрабатывает служебные команды. Возвращает true, если сообщение не нужно отдавать агенту.
func (b *Bot) handleCommand(ctx context.Context, chatID int64, text string) bool {
	if !strings.HasPrefix(text, "/") {
		return false
	}

	command := strings.ToLower(strings.TrimSpace(strings.SplitN(text, " ", 2)[0]))
	if at := strings.IndexByte(command, '@'); at > 0 {
		command = command[:at]
	}

	replyCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()

	switch command {
	case "/start", "/help":
		_, err := b.client.SendMessage(replyCtx, SendMessageParams{
			ChatID: chatID,
			Text: "Привет! Я ассистент разработчика в вашем workspace.\n\n" +
				"Пишите задачу обычным сообщением - агент выполнит её и покажет результат.\n" +
				"Изменения файлов и команды требуют подтверждения: нажмите кнопку под запросом " +
				"или ответьте на него текстом «да» / «нет».\n\n" +
				"Команды:\n" +
				"/new - начать новую сессию (история начнётся с чистого листа)\n" +
				"/status - текущая сессия и размер истории\n" +
				"/help - эта справка\n" +
				"/yes и /no - разрешить или отклонить висящий запрос подтверждения",
		})
		b.logCommandError(err)
		return true

	case "/yes", "/allow", "/ok":
		return b.replyApprovalCommand(replyCtx, chatID, true)

	case "/no", "/deny", "/cancel":
		return b.replyApprovalCommand(replyCtx, chatID, false)

	case "/new":
		// Создаём новую сессию: последующие ходы подхватят её как самую свежую.
		sess, err := b.store.CreateSession(replyCtx, strconv.FormatInt(chatID, 10), channelName)
		if err != nil {
			b.logger.Warn("failed to create session", "chat_id", chatID, "err", err)
			_, _ = b.client.SendMessage(replyCtx, SendMessageParams{ChatID: chatID, Text: "Не удалось создать новую сессию."})
			return true
		}
		_, err = b.client.SendMessage(replyCtx, SendMessageParams{
			ChatID: chatID,
			Text:   "Готово, начинаем новую сессию: " + sess.ID,
		})
		b.logCommandError(err)
		return true

	case "/status":
		userID := strconv.FormatInt(chatID, 10)
		sess, err := b.store.GetOrCreateSession(replyCtx, userID, channelName)
		if err != nil {
			b.logger.Warn("failed to load session", "chat_id", chatID, "err", err)
			_, _ = b.client.SendMessage(replyCtx, SendMessageParams{ChatID: chatID, Text: "Не удалось получить сессию."})
			return true
		}
		messages, err := b.store.ListMessages(replyCtx, sess.ID, 1000)
		if err != nil {
			b.logger.Warn("failed to list messages", "chat_id", chatID, "err", err)
		}
		summaryState := "нет"
		if strings.TrimSpace(sess.Summary) != "" {
			summaryState = "есть"
		}
		text := fmt.Sprintf("Сессия: %s\nСообщений в истории: %d\nСаммари: %s\nКанал: %s",
			sess.ID, len(messages), summaryState, sess.ActiveChannel)
		_, err = b.client.SendMessage(replyCtx, SendMessageParams{ChatID: chatID, Text: text})
		b.logCommandError(err)
		return true
	}

	// Неизвестная команда - пусть агент ответит сам (модель видит текст как запрос).
	return false
}

// replyApprovalCommand применяет /yes или /no к висящему запросу подтверждения.
func (b *Bot) replyApprovalCommand(ctx context.Context, chatID int64, allowed bool) bool {
	note, _ := b.approver.ResolveLatest(chatID, allowed)
	if _, err := b.client.SendMessage(ctx, SendMessageParams{ChatID: chatID, Text: note}); err != nil {
		b.logger.Warn("failed to send approval ack", "chat_id", chatID, "err", err)
	}
	return true
}

func (b *Bot) logCommandError(err error) {
	if err != nil {
		b.logger.Warn("telegram command failed", "err", err)
	}
}

// runTurn выполняет ход агента и отправляет результат в чат.
func (b *Bot) runTurn(ctx context.Context, chatID int64, prompt string) {
	lock := b.chatLock(chatID)
	lock.Lock()
	defer lock.Unlock()

	userID := strconv.FormatInt(chatID, 10)
	sess, err := b.store.GetOrCreateSession(ctx, userID, channelName)
	if err != nil {
		b.logger.Error("failed to get session", "chat_id", chatID, "err", err)
		b.reply(ctx, chatID, "Не удалось получить сессию: "+err.Error())
		return
	}

	// Контекст хода не должен обрываться вместе с циклом polling: даём агенту время на работу,
	// но сохраняем отмену по сигналу завершения процесса.
	turnCtx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	turnCtx = WithChatID(turnCtx, chatID)
	// Инструменты планирования (напоминания) узнают сессию и чат из контекста хода.
	turnCtx = reminders.WithContext(turnCtx, reminders.SessionContext{
		SessionID: sess.ID,
		Channel:   channelName,
		ChatID:    chatID,
	})

	// «Печатает…» гаснет примерно через 5 секунд, поэтому обновляем индикатор в фоне.
	stopTyping := b.startTyping(turnCtx, chatID)
	defer stopTyping()

	result, err := b.runner.RunTurn(turnCtx, sess.ID, prompt)
	if err != nil {
		b.logger.Error("agent turn failed", "chat_id", chatID, "session_id", sess.ID, "err", err)
		stopTyping()
		switch {
		case errors.Is(err, context.DeadlineExceeded):
			b.reply(ctx, chatID, "Не успел обработать запрос: превышено время ожидания.")
		case errors.Is(err, context.Canceled):
			b.reply(ctx, chatID, "Обработка отменена.")
		default:
			b.reply(ctx, chatID, "Ошибка обработки запроса: "+err.Error())
		}
		return
	}
	stopTyping()

	answer := strings.TrimSpace(result.Reply)
	if answer == "" {
		answer = "Готово, но модель не вернула текст."
	}
	b.reply(ctx, chatID, answer)

	// Сжатие истории выполняем после ответа: оно не должно задерживать пользователя.
	b.runner.CompactHistory(ctx, sess.ID)
}

// reply отправляет текст, переживая отмену родительского контекста.
func (b *Bot) reply(ctx context.Context, chatID int64, text string) {
	replyCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 60*time.Second)
	defer cancel()
	if _, err := b.client.SendMessage(replyCtx, SendMessageParams{ChatID: chatID, Text: text}); err != nil {
		b.logger.Warn("failed to send reply", "chat_id", chatID, "err", err)
	}
}

// startTyping запускает фоновое обновление индикатора «печатает». Возвращает функцию остановки.
func (b *Bot) startTyping(ctx context.Context, chatID int64) func() {
	typingCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})

	go func() {
		defer close(done)
		ticker := time.NewTicker(4 * time.Second)
		defer ticker.Stop()

		if err := b.client.SendChatAction(typingCtx, chatID); err != nil {
			b.logger.Debug("failed to send chat action", "err", err)
		}
		for {
			select {
			case <-typingCtx.Done():
				return
			case <-ticker.C:
				if err := b.client.SendChatAction(typingCtx, chatID); err != nil {
					b.logger.Debug("failed to send chat action", "err", err)
				}
			}
		}
	}()

	var once sync.Once
	return func() {
		once.Do(func() {
			cancel()
			<-done
		})
	}
}

// chatLock возвращает мьютекс конкретного чата, создавая его при необходимости.
func (b *Bot) chatLock(chatID int64) *sync.Mutex {
	b.turnMu.Lock()
	defer b.turnMu.Unlock()
	lock, ok := b.turns[chatID]
	if !ok {
		lock = &sync.Mutex{}
		b.turns[chatID] = lock
	}
	return lock
}

func username(u *User) string {
	if u == nil {
		return ""
	}
	if u.Username != "" {
		return u.Username
	}
	return u.FirstName
}
