package telegram

import (
	"errors"
	"strings"
	"unicode/utf8"
)

const (
	// maxMessageChars — лимит Telegram на длину текста сообщения.
	maxMessageChars = 4096
	// messagesPerAction — сколько частей отправляем до повторного sendChatAction.
	messagesPerAction = 3
)

// asAPIError разворачивает ошибку в *APIError, если она такого типа.
func asAPIError(err error, target **APIError) bool {
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		*target = apiErr
		return true
	}
	return false
}

// truncateRunes обрезает строку до max рун, добавляя многоточие.
func truncateRunes(value string, max int) string {
	if max <= 0 || utf8.RuneCountInString(value) <= max {
		return value
	}
	runes := []rune(value)
	return string(runes[:max-1]) + "…"
}

// splitMessage делит текст на части по лимиту Telegram, стараясь рвать по переводу строки,
// затем по пробелу, и только в крайнем случае — посреди слова.
func splitMessage(text string, limit int) []string {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	if limit <= 0 {
		limit = maxMessageChars
	}

	var chunks []string
	rest := []rune(text)
	for len(rest) > limit {
		cut := limit
		window := string(rest[:limit])
		if idx := strings.LastIndex(window, "\n"); idx > 0 {
			cut = utf8.RuneCountInString(window[:idx]) + 1
		} else if idx := strings.LastIndex(window, " "); idx > 0 {
			cut = utf8.RuneCountInString(window[:idx]) + 1
		}

		chunk := strings.TrimSpace(string(rest[:cut]))
		if chunk != "" {
			chunks = append(chunks, chunk)
		}
		rest = rest[cut:]
		for len(rest) > 0 && (rest[0] == '\n' || rest[0] == ' ') {
			rest = rest[1:]
		}
	}
	if tail := strings.TrimSpace(string(rest)); tail != "" {
		chunks = append(chunks, tail)
	}
	return chunks
}
