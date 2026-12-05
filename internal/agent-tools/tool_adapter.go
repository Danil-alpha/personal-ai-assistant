package agent

import (
	"context"
	"encoding/json"

	"personal-ai-assistant/internal/gateway"
	"personal-ai-assistant/internal/tools"
)

// FromExternalTool адаптирует инструмент из пакета internal/tools под интерфейс agent.Tool.
func FromExternalTool(t tools.Tool) Tool {
	if t == nil {
		return nil
	}
	return externalToolAdapter{inner: t}
}

type externalToolAdapter struct {
	inner tools.Tool
}

func (a externalToolAdapter) Name() string {
	return a.inner.Name()
}

func (a externalToolAdapter) Definition() gateway.ToolDefinition {
	return a.inner.Definition()
}

func (a externalToolAdapter) Execute(ctx context.Context, argsJSON string) (string, error) {
	return a.inner.Execute(ctx, json.RawMessage(argsJSON))
}
