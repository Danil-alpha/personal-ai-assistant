package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"personal-ai-assistant/internal/gateway"
)

// InstructionsTool даёт модели возможность запросить AGENTS.md / SKILL.md,
// применимые к конкретному файлу или каталогу, перед чтением или правкой.
type InstructionsTool struct {
	registry *Registry
}

// NewInstructionsTool регистрирует инструмент load_instructions в реестре.
func NewInstructionsTool(r *Registry) *InstructionsTool {
	return &InstructionsTool{registry: r}
}

func (t *InstructionsTool) Name() string {
	return "load_instructions"
}

func (t *InstructionsTool) Definition() gateway.ToolDefinition {
	return gateway.ToolDefinition{
		Type: "function",
		Function: gateway.FunctionDefinition{
			Name:        "load_instructions",
			Description: "Load project instructions (AGENTS.md and SKILL.md files) that apply to a workspace file or directory. Files closer to the target take precedence and are listed after the root-level files. Call this before editing files in an unfamiliar directory.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"path": map[string]any{
						"type":        "string",
						"description": "Relative file or directory path inside the workspace (default '.').",
					},
				},
			},
		},
	}
}

type instructionsArgs struct {
	Path string `json:"path"`
}

func (t *InstructionsTool) Execute(ctx context.Context, raw json.RawMessage) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}

	var args instructionsArgs
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &args); err != nil {
			return "", fmt.Errorf("parse arguments: %w", err)
		}
	}
	args.Path = strings.TrimSpace(args.Path)
	if args.Path == "" {
		args.Path = "."
	}

	instructions, err := t.registry.LoadInstructionsFor(args.Path)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(instructions) == "" {
		return "No AGENTS.md or SKILL.md files apply to this path.", nil
	}
	return instructions, nil
}
