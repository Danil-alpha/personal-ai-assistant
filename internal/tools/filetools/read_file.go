package filetools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"personal-ai-assistant/internal/gateway"
	"personal-ai-assistant/internal/tools/sandbox"
)

type ReadFile struct {
	root string
}

func NewReadFile(root string) *ReadFile {
	return &ReadFile{root: root}
}

func (t *ReadFile) Name() string {
	return "read_file"
}

func (t *ReadFile) Definition() gateway.ToolDefinition {
	return gateway.ToolDefinition{
		Type: "function",
		Function: gateway.FunctionDefinition{
			Name:        "read_file",
			Description: "Read a UTF-8 text file inside the workspace. Paths are relative to the workspace root. Sensitive files such as .env and private keys are not accessible.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"path": map[string]any{
						"type":        "string",
						"description": "Relative file path inside the workspace.",
					},
				},
				"required": []string{"path"},
			},
		},
	}
}

type readFileArgs struct {
	Path string `json:"path"`
}

func (t *ReadFile) Execute(ctx context.Context, raw json.RawMessage) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}

	var args readFileArgs
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &args); err != nil {
			return "", fmt.Errorf("parse arguments: %w", err)
		}
	}
	args.Path = strings.TrimSpace(args.Path)
	if args.Path == "" {
		return "", fmt.Errorf("path is required")
	}

	abs, rel, err := sandbox.Resolve(t.root, args.Path)
	if err != nil {
		return "", err
	}
	if sandbox.IsBlocked(rel) {
		return "", fmt.Errorf("access to %q is not allowed", rel)
	}

	info, err := os.Stat(abs)
	if err != nil {
		return "", err
	}
	if info.IsDir() {
		return "", fmt.Errorf("%q is a directory; use list_dir", rel)
	}
	if info.Size() > sandbox.MaxFileSize {
		return "", fmt.Errorf("file %q is too large (%d bytes, limit %d)", rel, info.Size(), sandbox.MaxFileSize)
	}

	data, err := os.ReadFile(abs)
	if err != nil {
		return "", err
	}
	if isBinary(data) {
		return "", fmt.Errorf("file %q appears to be binary", rel)
	}

	return string(data), nil
}

func isBinary(data []byte) bool {
	n := len(data)
	if n > 8000 {
		n = 8000
	}
	for _, b := range data[:n] {
		if b == 0 {
			return true
		}
	}
	return false
}
