package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"personal-ai-assistant/internal/gateway"
	"personal-ai-assistant/internal/tools/skills"
)

// LoadSkillTool отдаёт модели полное тело скилла (стандарт Agent Skills).
// Список доступных скиллов с описаниями попадает в системный промпт через Registry.SkillsPrompt.
type LoadSkillTool struct {
	catalog *skills.Catalog
}

// NewLoadSkillTool создаёт инструмент load_skill поверх каталога скиллов workspace.
func NewLoadSkillTool(catalog *skills.Catalog) *LoadSkillTool {
	return &LoadSkillTool{catalog: catalog}
}

func (t *LoadSkillTool) Name() string {
	return "load_skill"
}

func (t *LoadSkillTool) Definition() gateway.ToolDefinition {
	return gateway.ToolDefinition{
		Type: "function",
		Function: gateway.FunctionDefinition{
			Name:        "load_skill",
			Description: "Load the full instructions of a skill by name. Skills are listed in the system prompt as \"name — description\"; call this when a task matches a description and follow the returned instructions. Companion files of the skill (references/, scripts/, assets/) can be read with read_file using the skill directory from the response.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"name": map[string]any{
						"type":        "string",
						"description": "Skill name exactly as listed in the system prompt.",
					},
				},
				"required": []string{"name"},
			},
		},
	}
}

type loadSkillArgs struct {
	Name string `json:"name"`
}

func (t *LoadSkillTool) Execute(ctx context.Context, raw json.RawMessage) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}

	var args loadSkillArgs
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &args); err != nil {
			return "", fmt.Errorf("parse arguments: %w", err)
		}
	}
	args.Name = strings.TrimSpace(args.Name)
	if args.Name == "" {
		return "", fmt.Errorf("name is required")
	}

	skill, ok := t.catalog.Get(args.Name)
	if !ok {
		if names := t.catalog.Names(); len(names) > 0 {
			return "", fmt.Errorf("unknown skill %q; available skills: %s", args.Name, strings.Join(names, ", "))
		}
		return "", fmt.Errorf("unknown skill %q; no skills are installed in %s/", args.Name, skills.DirName)
	}

	var out strings.Builder
	fmt.Fprintf(&out, "Skill %q from %s\n", skill.Name, skill.Dir)
	if skill.License != "" {
		fmt.Fprintf(&out, "License: %s\n", skill.License)
	}
	if skill.Compatibility != "" {
		fmt.Fprintf(&out, "Compatibility: %s\n", skill.Compatibility)
	}
	if skill.AllowedTools != "" {
		fmt.Fprintf(&out, "Allowed tools: %s\n", skill.AllowedTools)
	}
	out.WriteString("\n")
	if skill.Body == "" {
		out.WriteString("(the skill has no instructions)\n")
	} else {
		out.WriteString(skill.Body + "\n")
	}
	return out.String(), nil
}
