package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// maxResponseBytes ограничивает тело ответа Bot API: getUpdates может вернуть объёмный JSON.
const maxResponseBytes = 8 * 1024 * 1024

// Client - минимальный клиент Telegram Bot API на стандартной библиотеке.
// Поддерживается только то, что нужно боту: long polling и отправка сообщений.
type Client struct {
	baseURL    string
	token      string
	httpClient *http.Client
}

// NewClient создаёт клиент. token - значение из @BotFather.
func NewClient(token string) *Client {
	return &Client{
		baseURL: "https://api.telegram.org",
		token:   token,
		httpClient: &http.Client{
			// Таймаут заведомо больше long polling, иначе getUpdates будет обрываться.
			Timeout: 90 * time.Second,
		},
	}
}

// Update - входящее обновление от Telegram. Разбираются только нужные поля.
type Update struct {
	UpdateID      int64          `json:"update_id"`
	Message       *Message       `json:"message"`
	CallbackQuery *CallbackQuery `json:"callback_query"`
}

// Message - сообщение в чате.
type Message struct {
	MessageID int64  `json:"message_id"`
	Date      int64  `json:"date"`
	Text      string `json:"text"`
	Chat      Chat   `json:"chat"`
	From      *User  `json:"from"`
	// ReplyTo - сообщение, на которое отвечает пользователь (reply), если оно есть.
	ReplyTo *Message `json:"reply_to_message,omitempty"`
}

// Chat - чат Telegram.
type Chat struct {
	ID   int64  `json:"id"`
	Type string `json:"type"`
}

// User - пользователь Telegram.
type User struct {
	ID        int64  `json:"id"`
	IsBot     bool   `json:"is_bot"`
	FirstName string `json:"first_name"`
	Username  string `json:"username"`
}

// CallbackQuery - нажатие инлайн-кнопки.
type CallbackQuery struct {
	ID      string   `json:"id"`
	From    User     `json:"from"`
	Message *Message `json:"message"`
	Data    string   `json:"data"`
}

// InlineButton - кнопка инлайн-клавиатуры.
type InlineButton struct {
	Text         string `json:"text"`
	CallbackData string `json:"callback_data,omitempty"`
}

// InlineKeyboard - инлайн-клавиатура под сообщением.
type InlineKeyboard struct {
	InlineKeyboard [][]InlineButton `json:"inline_keyboard"`
}

// SendMessageParams - параметры отправки сообщения.
type SendMessageParams struct {
	ChatID      int64
	Text        string
	ReplyMarkup *InlineKeyboard
	// ForceReply заставляет клиент показать поле ввода с ответом на это сообщение.
	ForceReply bool
}

// ReplyKeyboardRemove убирает клавиатуру под сообщением.
const ReplyKeyboardRemove = "reply_keyboard_remove"

type apiResponse struct {
	OK          bool            `json:"ok"`
	Result      json.RawMessage `json:"result"`
	Description string          `json:"description"`
	ErrorCode   int             `json:"error_code"`
	Parameters  struct {
		RetryAfter int `json:"retry_after"`
	} `json:"parameters"`
}

// APIError - ошибка, вернувшаяся от Bot API с кодом ответа.
type APIError struct {
	Code        int
	Description string
	RetryAfter  int
}

func (e *APIError) Error() string {
	if e.RetryAfter > 0 {
		return fmt.Sprintf("telegram api error %d: %s (retry after %ds)", e.Code, e.Description, e.RetryAfter)
	}
	return fmt.Sprintf("telegram api error %d: %s", e.Code, e.Description)
}

func (c *Client) call(ctx context.Context, method string, payload any, out any) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("marshal %s request: %w", method, err)
	}

	url := c.baseURL + "/bot" + c.token + "/" + method
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("create %s request: %w", method, err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("send %s request: %w", method, err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return fmt.Errorf("read %s response: %w", method, err)
	}

	var envelope apiResponse
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return fmt.Errorf("unmarshal %s response: %w", method, err)
	}
	if !envelope.OK {
		return &APIError{
			Code:        envelope.ErrorCode,
			Description: envelope.Description,
			RetryAfter:  envelope.Parameters.RetryAfter,
		}
	}
	if out == nil || len(envelope.Result) == 0 {
		return nil
	}
	if err := json.Unmarshal(envelope.Result, out); err != nil {
		return fmt.Errorf("unmarshal %s result: %w", method, err)
	}
	return nil
}

// GetUpdates забирает обновления через long polling. Возвращается не позже timeout или отмены ctx.
func (c *Client) GetUpdates(ctx context.Context, offset int64, timeout time.Duration) ([]Update, error) {
	payload := map[string]any{
		"offset":          offset,
		"limit":           50,
		"timeout":         int(timeout.Seconds()),
		"allowed_updates": []string{"message", "callback_query"},
	}
	var updates []Update
	if err := c.call(ctx, "getUpdates", payload, &updates); err != nil {
		return nil, err
	}
	return updates, nil
}

// SendMessage отправляет текст в чат и возвращает id отправленного сообщения.
// Длинный текст разбивается на части, чтобы уложиться в лимит Telegram (4096 символов).
func (c *Client) SendMessage(ctx context.Context, p SendMessageParams) (int64, error) {
	chunks := splitMessage(p.Text, maxMessageChars)
	if len(chunks) == 0 {
		return 0, fmt.Errorf("send message: empty text")
	}

	var lastID int64
	for i, chunk := range chunks {
		payload := map[string]any{
			"chat_id":                  p.ChatID,
			"text":                     chunk,
			"disable_web_page_preview": true,
		}
		// Клавиатура крепится к последней части, чтобы кнопки были внизу.
		if i == len(chunks)-1 {
			if p.ReplyMarkup != nil {
				payload["reply_markup"] = p.ReplyMarkup
			} else if p.ForceReply {
				payload["reply_markup"] = map[string]any{
					"force_reply":             true,
					"input_field_placeholder": "да / нет",
				}
			}
		}

		var sent struct {
			MessageID int64 `json:"message_id"`
		}
		if err := c.call(ctx, "sendMessage", payload, &sent); err != nil {
			return lastID, err
		}
		lastID = sent.MessageID
	}
	return lastID, nil
}

// EditMessageText заменяет текст и клавиатуру уже отправленного сообщения.
// Если сообщение не изменилось, Telegram возвращает ошибку 400 - она считается успехом.
func (c *Client) EditMessageText(ctx context.Context, chatID, messageID int64, text string, markup *InlineKeyboard) error {
	payload := map[string]any{
		"chat_id":                  chatID,
		"message_id":               messageID,
		"text":                     truncateRunes(text, maxMessageChars),
		"disable_web_page_preview": true,
	}
	// Пустая инлайн-клавиатура убирает кнопки из-под сообщения.
	if markup != nil {
		payload["reply_markup"] = markup
	}
	if err := c.call(ctx, "editMessageText", payload, nil); err != nil {
		var apiErr *APIError
		if asAPIError(err, &apiErr) && apiErr.Code == 400 &&
			strings.Contains(strings.ToLower(apiErr.Description), "not modified") {
			return nil
		}
		return err
	}
	return nil
}

// RemoveInlineKeyboard убирает инлайн-кнопки, оставляя текст сообщения как есть.
// Используется, когда сообщение с кнопками уже нельзя переписать (например, оно слишком длинное).
func (c *Client) RemoveInlineKeyboard(ctx context.Context, chatID, messageID int64) error {
	payload := map[string]any{
		"chat_id":      chatID,
		"message_id":   messageID,
		"reply_markup": &InlineKeyboard{InlineKeyboard: [][]InlineButton{}},
	}
	if err := c.call(ctx, "editMessageReplyMarkup", payload, nil); err != nil {
		var apiErr *APIError
		if asAPIError(err, &apiErr) && apiErr.Code == 400 &&
			strings.Contains(strings.ToLower(apiErr.Description), "not modified") {
			return nil
		}
		return err
	}
	return nil
}

// AnswerCallbackQuery подтверждает нажатие кнопки, чтобы у клиента убрался индикатор загрузки.
func (c *Client) AnswerCallbackQuery(ctx context.Context, callbackID, text string) error {
	payload := map[string]any{"callback_query_id": callbackID}
	if text != "" {
		payload["text"] = truncateRunes(text, 200)
	}
	return c.call(ctx, "answerCallbackQuery", payload, nil)
}

// SendChatAction показывает собеседнику, что бот печатает.
func (c *Client) SendChatAction(ctx context.Context, chatID int64) error {
	return c.call(ctx, "sendChatAction", map[string]any{
		"chat_id": chatID,
		"action":  "typing",
	}, nil)
}
