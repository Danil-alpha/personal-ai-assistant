package github

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"personal-ai-assistant/internal/gateway"
)

// Read - инструмент github_read: GET-запросы к GitHub API. Состояние не меняет,
// подтверждение не требуется.
type Read struct {
	client *client
}

// NewRead создаёт инструмент github_read.
func NewRead(cfg Config) *Read {
	return &Read{client: newClient(cfg)}
}

func (t *Read) Name() string {
	return "github_read"
}

func (t *Read) Definition() gateway.ToolDefinition {
	return gateway.ToolDefinition{
		Type: "function",
		Function: gateway.FunctionDefinition{
			Name:        "github_read",
			Description: "Read from the GitHub REST API with a GET request. Pass the API path (it must start with /) and optional query parameters. Authentication uses GITHUB_TOKEN when configured; public data is available without it but with a lower rate limit. Use it for repositories, issues, pull requests, commits, releases, workflow runs, users and search. Never pass a full URL: only paths relative to the configured GitHub API host are allowed.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"path": map[string]any{
						"type":        "string",
						"description": "GitHub API path starting with /, e.g. /repos/owner/repo/issues or /search/issues.",
					},
					"query": map[string]any{
						"type":        "object",
						"description": "Optional query parameters, e.g. {\"state\":\"open\",\"per_page\":\"50\"}.",
						"additionalProperties": map[string]any{
							"type": "string",
						},
					},
					"accept": map[string]any{
						"type":        "string",
						"description": "Optional Accept header. For example application/vnd.github.raw+json returns raw file content from the contents API, and application/vnd.github.diff returns a pull request diff.",
					},
				},
				"required": []string{"path"},
			},
		},
	}
}

type readArgs struct {
	Path   string            `json:"path"`
	Query  map[string]string `json:"query"`
	Accept string            `json:"accept"`
}

func (t *Read) Execute(ctx context.Context, raw json.RawMessage) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}

	var args readArgs
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &args); err != nil {
			return "", fmt.Errorf("parse arguments: %w", err)
		}
	}
	args.Path = strings.TrimSpace(args.Path)
	return t.client.do(ctx, http.MethodGet, args.Path, args.Query, nil, strings.TrimSpace(args.Accept))
}
