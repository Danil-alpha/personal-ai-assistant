package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"personal-ai-assistant/internal/gateway"
	"personal-ai-assistant/internal/tools"
)

func executeToolCall(ctx context.Context, registry *tools.Registry, call gateway.ToolCall) (result string) {
	argsJSON := call.Function.Arguments
	if strings.TrimSpace(argsJSON) != "" && !json.Valid([]byte(argsJSON)) {
		return `{"error":"invalid JSON arguments"}`
	}

	defer func() {
		if recovered := recover(); recovered != nil {
			result = fmt.Sprintf(`{"error":%q}`, fmt.Sprintf("tool panic: %v", recovered))
		}
	}()

	output, err := registry.ExecuteCall(ctx, call)
	if err != nil {
		return fmt.Sprintf(`{"error":%q}`, err.Error())
	}
	return strings.ToValidUTF8(output, "\uFFFD")
}
