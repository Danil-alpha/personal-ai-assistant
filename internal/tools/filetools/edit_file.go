package filetools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"personal-ai-assistant/internal/gateway"
	"personal-ai-assistant/internal/tools/sandbox"
)

type EditFile struct {
	root string
}

func NewEditFile(root string) *EditFile {
	return &EditFile{root: root}
}

func (t *EditFile) Name() string {
	return "edit_file"
}

// RequiresApproval помечает инструмент как изменяющий файлы.
func (t *EditFile) RequiresApproval() bool {
	return true
}

func (t *EditFile) Definition() gateway.ToolDefinition {
	return gateway.ToolDefinition{
		Type: "function",
		Function: gateway.FunctionDefinition{
			Name:        "edit_file",
			Description: "Replace one exact text fragment in an existing UTF-8 text file inside the workspace. The old_text fragment must occur exactly once in the file; include enough surrounding lines to make it unique. Paths are relative to the workspace root. Sensitive files such as .env and private keys are not accessible.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"path": map[string]any{
						"type":        "string",
						"description": "Relative path of an existing text file inside the workspace.",
					},
					"old_text": map[string]any{
						"type":        "string",
						"description": "Exact text to replace, including whitespace and line breaks.",
					},
					"new_text": map[string]any{
						"type":        "string",
						"description": "Replacement text. An empty string deletes old_text.",
					},
				},
				"required": []string{"path", "old_text", "new_text"},
			},
		},
	}
}

type editFileArgs struct {
	Path    string `json:"path"`
	OldText string `json:"old_text"`
	NewText string `json:"new_text"`
}

func (t *EditFile) Execute(ctx context.Context, raw json.RawMessage) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}

	var args editFileArgs
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &args); err != nil {
			return "", fmt.Errorf("parse arguments: %w", err)
		}
	}
	args.Path = strings.TrimSpace(args.Path)
	if args.Path == "" {
		return "", fmt.Errorf("path is required")
	}
	if args.OldText == "" {
		return "", fmt.Errorf("old_text is required and must not be empty")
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
		return "", fmt.Errorf("%q is a directory", rel)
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

	content := string(data)
	count := strings.Count(content, args.OldText)
	if count == 0 {
		return "", fmt.Errorf("old_text not found in %q", rel)
	}
	if count > 1 {
		return "", fmt.Errorf("old_text occurs %d times in %q; add surrounding context to make it unique", count, rel)
	}

	updated := strings.Replace(content, args.OldText, args.NewText, 1)
	if len(updated) > sandbox.MaxFileSize {
		return "", fmt.Errorf("edited file would exceed limit of %d bytes", sandbox.MaxFileSize)
	}
	if strings.ContainsRune(updated, '\x00') {
		return "", fmt.Errorf("new_text contains null bytes")
	}

	if err := os.WriteFile(abs, []byte(updated), info.Mode().Perm()); err != nil {
		return "", fmt.Errorf("write %q: %w", rel, err)
	}

	return fmt.Sprintf("Edited %s (replaced 1 occurrence)", filepath.ToSlash(rel)), nil
}
