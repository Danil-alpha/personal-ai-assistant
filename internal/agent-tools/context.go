package agent

import (
	"os"
	"path/filepath"
	"strings"
)

const maxInstructionsBytes = 16 * 1024

// LoadAgentsMD читает AGENTS.md из указанной директории, если файл существует.
// Если файла нет — возвращает пустую строку без ошибки.
func LoadAgentsMD(rootDir string) (string, error) {
	if rootDir == "" {
		rootDir = "."
	}
	path := filepath.Join(rootDir, "AGENTS.md")
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", err
	}
	content := strings.TrimSpace(string(data))
	if content == "" {
		return "", nil
	}
	if len(content) > maxInstructionsBytes {
		content = content[:maxInstructionsBytes] + "\n...[truncated]"
	}
	return content, nil
}

// BuildSystemPrompt собирает системный промпт с опциональными инструкциями проекта и саммари сессии.
func BuildSystemPrompt(basePrompt, agentsMD, sessionSummary string) string {
	var parts []string
	if b := strings.TrimSpace(basePrompt); b != "" {
		parts = append(parts, b)
	}
	if a := strings.TrimSpace(agentsMD); a != "" {
		parts = append(parts, "## Инструкции проекта (AGENTS.md)\n"+a)
	}
	if s := strings.TrimSpace(sessionSummary); s != "" {
		parts = append(parts, "## Контекст предыдущих сообщений\n"+s)
	}
	return strings.Join(parts, "\n\n")
}
