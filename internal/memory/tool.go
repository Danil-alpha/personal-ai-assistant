package memory

import (
	"context"
	"encoding/json"
	"fmt"

	"personal-ai-assistant/internal/gateway"
)

// SaveTool - инструмент save_memory: сохраняет воспоминание по запросу модели.
type SaveTool struct {
	svc    *Service
	userID string
}

func NewSaveTool(svc *Service, userID string) *SaveTool {
	return &SaveTool{svc: svc, userID: userID}
}

func (t *SaveTool) Name() string {
	return "save_memory"
}

func (t *SaveTool) Definition() gateway.ToolDefinition {
	return gateway.ToolDefinition{
		Type: "function",
		Function: gateway.FunctionDefinition{
			Name:        "save_memory",
			Description: "Save a durable fact worth remembering in future sessions: user preferences, decisions, environment, long-term goals. Call it when the user asks to remember something or shares such a fact. Do not save one-off details of the current dialogue.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"content": map[string]any{
						"type":        "string",
						"description": "Self-contained statement of the fact, in one or two sentences.",
					},
					"tags": map[string]any{
						"type": "array",
						"items": map[string]any{
							"type": "string",
						},
						"description": "Optional short labels, for example [\"preference\", \"project\"].",
					},
				},
				"required": []string{"content"},
			},
		},
	}
}

type saveMemoryArgs struct {
	Content string   `json:"content"`
	Tags    []string `json:"tags"`
}

type saveMemoryResult struct {
	ID     int64  `json:"id"`
	Status string `json:"status"`
}

func (t *SaveTool) Execute(ctx context.Context, raw json.RawMessage) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}

	var args saveMemoryArgs
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &args); err != nil {
			return "", fmt.Errorf("parse arguments: %w", err)
		}
	}

	res, err := t.svc.Remember(ctx, t.userID, args.Content, args.Tags)
	if err != nil {
		return "", err
	}

	status := "saved"
	if res.Duplicate {
		status = "duplicate"
	}
	out, err := json.Marshal(saveMemoryResult{ID: res.Memory.ID, Status: status})
	if err != nil {
		return "", err
	}
	return string(out), nil
}
