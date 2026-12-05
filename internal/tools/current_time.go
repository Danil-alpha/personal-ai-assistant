package tools

import (
	"context"
	"encoding/json"
	"time"

	"personal-ai-assistant/internal/gateway"
)

type CurrentTimeTool struct{}

func (CurrentTimeTool) Name() string {
	return "get_current_time"
}

func (CurrentTimeTool) Definition() gateway.ToolDefinition {
	return gateway.ToolDefinition{
		Type: "function",
		Function: gateway.FunctionDefinition{
			Name:        "get_current_time",
			Description: "Return the current local time in RFC3339 format.",
			Parameters: map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
		},
	}
}

func (CurrentTimeTool) Execute(ctx context.Context, _ json.RawMessage) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	result, err := json.Marshal(map[string]string{"now": time.Now().Format(time.RFC3339)})
	if err != nil {
		return "", err
	}
	return string(result), nil
}
