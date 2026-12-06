package agent

import (
	"strings"
)

// BuildSystemPrompt собирает системный промпт с опциональными инструкциями проекта.
func BuildSystemPrompt(basePrompt, instructions string) string {
	prompt := appendSection("", basePrompt)
	if instructions = strings.TrimSpace(instructions); instructions != "" {
		prompt = appendSection(prompt, "## Инструкции проекта\n"+instructions)
	}
	return prompt
}

// AppendSummary добавляет к системному промпту саммари предыдущих сообщений сессии.
func AppendSummary(prompt, sessionSummary string) string {
	if s := strings.TrimSpace(sessionSummary); s != "" {
		return appendSection(prompt, "## Контекст предыдущих сообщений\n"+s)
	}
	return prompt
}

// AppendSkills добавляет к системному промпту список доступных скиллов (стандарт Agent Skills).
// В промпт попадают только имена и описания; полное тело модели загружает через load_skill.
func AppendSkills(prompt, skills string) string {
	if s := strings.TrimSpace(skills); s != "" {
		return appendSection(prompt, "## Доступные скиллы\nСкиллы — готовые инструкции для типовых задач. Если задача подходит под описание скилла, вызови load_skill с его именем и следуй инструкциям. Дополнительные файлы из каталога скилла читай через read_file.\n"+s)
	}
	return prompt
}

// appendSection добавляет секцию к промпту через пустую строку, пропуская пустые части.
func appendSection(prompt, section string) string {
	switch {
	case strings.TrimSpace(section) == "":
		return prompt
	case strings.TrimSpace(prompt) == "":
		return section
	default:
		return strings.TrimSpace(prompt) + "\n\n" + section
	}
}
