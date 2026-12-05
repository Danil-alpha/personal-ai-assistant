package agent

import (
	"context"
	"fmt"
	"time"

	"personal-ai-assistant/internal/gateway"
)

// CurrentTimeTool возвращает текущее локальное время в формате RFC3339.
type CurrentTimeTool struct{}

func (CurrentTimeTool) Name() string { return "get_current_time" }

func (CurrentTimeTool) Definition() gateway.ToolDefinition {
	return gateway.ToolDefinition{
		Type: "function",
		Function: gateway.FunctionDefinition{
			Name:        "get_current_time",
			Description: "Возвращает текущее локальное время в формате RFC3339",
			Parameters: map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
		},
	}
}

func (CurrentTimeTool) Execute(_ context.Context, _ string) (string, error) {
	return fmt.Sprintf(`{"now":%q}`, time.Now().Format(time.RFC3339)), nil
}
