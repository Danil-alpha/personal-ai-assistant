package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"personal-ai-assistant/internal/gateway"
)

type ToolAdapter struct {
	client   *Client
	fullName string
	info     ToolInfo
}

func WrapTools(client *Client, tools []ToolInfo) []*ToolAdapter {
	out := make([]*ToolAdapter, 0, len(tools))
	for _, t := range tools {
		sanitizedServer := sanitizeName(t.ServerName)
		sanitizedTool := sanitizeName(t.Name)
		out = append(out, &ToolAdapter{
			client:   client,
			fullName: fmt.Sprintf("mcp_%s_%s", sanitizedServer, sanitizedTool),
			info:     t,
		})
	}
	return out
}

func (a *ToolAdapter) Name() string {
	return a.fullName
}

func (a *ToolAdapter) Definition() gateway.ToolDefinition {
	desc := a.info.Description
	if desc != "" {
		desc = fmt.Sprintf("[MCP:%s] %s", a.info.ServerName, desc)
	} else {
		desc = fmt.Sprintf("[MCP:%s] tool %s", a.info.ServerName, a.info.Name)
	}

	params := a.info.InputSchema
	if len(params) == 0 {
		params = map[string]any{
			"type":       "object",
			"properties": map[string]any{},
		}
	}

	return gateway.ToolDefinition{
		Type: "function",
		Function: gateway.FunctionDefinition{
			Name:        a.fullName,
			Description: desc,
			Parameters:  params,
		},
	}
}

func (a *ToolAdapter) Execute(_ context.Context, rawArgs json.RawMessage) (string, error) {
	return a.client.CallTool(a.info.Name, rawArgs)
}

func sanitizeName(s string) string {
	r := strings.NewReplacer("-", "_", ".", "_", "/", "_", ":", "_", " ", "_")
	return strings.ToLower(r.Replace(strings.TrimSpace(s)))
}
