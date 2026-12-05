package agent

import (
	"strings"
)

// BuildSystemPrompt собирает системный промпт с опциональными инструкциями проекта и саммари сессии.
func BuildSystemPrompt(basePrompt, instructions, sessionSummary string) string {
	var parts []string
	if b := strings.TrimSpace(basePrompt); b != "" {
		parts = append(parts, b)
	}
	if instructions = strings.TrimSpace(instructions); instructions != "" {
		parts = append(parts, "## Инструкции проекта\n"+instructions)
	}
	if s := strings.TrimSpace(sessionSummary); s != "" {
		parts = append(parts, "## Контекст предыдущих сообщений\n"+s)
	}
	return strings.Join(parts, "\n\n")
}
