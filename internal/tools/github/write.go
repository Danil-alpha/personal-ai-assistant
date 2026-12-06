package github

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"personal-ai-assistant/internal/gateway"
)

// Write - инструмент github_write: POST, PATCH, PUT и DELETE к GitHub API.
// Меняет внешнее состояние, поэтому требует подтверждения пользователя.
type Write struct {
	client *client
}

// NewWrite создаёт инструмент github_write.
func NewWrite(cfg Config) *Write {
	return &Write{client: newClient(cfg)}
}

func (t *Write) Name() string {
	return "github_write"
}

// RequiresApproval помечает инструмент как изменяющий состояние на GitHub.
func (t *Write) RequiresApproval() bool {
	return true
}

func (t *Write) Definition() gateway.ToolDefinition {
	return gateway.ToolDefinition{
		Type: "function",
		Function: gateway.FunctionDefinition{
			Name:        "github_write",
			Description: "Create, update or delete GitHub resources with a POST, PATCH, PUT or DELETE request. Requires a configured GITHUB_TOKEN and user approval. Pass the API path starting with / and an optional JSON body. Use it to open or close issues, comment, create pull requests, update labels, merge, etc. Never pass a full URL: only paths relative to the configured GitHub API host are allowed.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"method": map[string]any{
						"type":        "string",
						"enum":        []string{"POST", "PATCH", "PUT", "DELETE"},
						"description": "HTTP method of the request.",
					},
					"path": map[string]any{
						"type":        "string",
						"description": "GitHub API path starting with /, e.g. /repos/owner/repo/issues/42/comments.",
					},
					"query": map[string]any{
						"type":        "object",
						"description": "Optional query parameters, e.g. {\"per_page\":\"50\"}.",
						"additionalProperties": map[string]any{
							"type": "string",
						},
					},
					"body": map[string]any{
						"type":        "object",
						"description": "Optional JSON body of the request, e.g. {\"title\":\"Bug\",\"body\":\"Details\"}.",
					},
				},
				"required": []string{"method", "path"},
			},
		},
	}
}

type writeArgs struct {
	Method string            `json:"method"`
	Path   string            `json:"path"`
	Query  map[string]string `json:"query"`
	Body   json.RawMessage   `json:"body"`
}

func (t *Write) Execute(ctx context.Context, raw json.RawMessage) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}

	var args writeArgs
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &args); err != nil {
			return "", fmt.Errorf("parse arguments: %w", err)
		}
	}
	args.Method = strings.ToUpper(strings.TrimSpace(args.Method))
	switch args.Method {
	case http.MethodPost, http.MethodPatch, http.MethodPut, http.MethodDelete:
	default:
		return "", fmt.Errorf("method must be one of POST, PATCH, PUT, DELETE (use github_read for GET)")
	}
	if strings.TrimSpace(t.client.cfg.Token) == "" {
		return "", fmt.Errorf("GITHUB_TOKEN is not configured; cannot perform %s requests", args.Method)
	}
	if len(args.Body) == 0 || string(args.Body) == "null" {
		args.Body = nil
	}
	return t.client.do(ctx, args.Method, strings.TrimSpace(args.Path), args.Query, args.Body, "")
}
