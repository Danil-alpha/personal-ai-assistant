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

type WriteFile struct {
	root string
}

func NewWriteFile(root string) *WriteFile {
	return &WriteFile{root: root}
}

func (t *WriteFile) Name() string {
	return "write_file"
}

// RequiresApproval помечает инструмент как изменяющий файлы.
func (t *WriteFile) RequiresApproval() bool {
	return true
}

func (t *WriteFile) Definition() gateway.ToolDefinition {
	return gateway.ToolDefinition{
		Type: "function",
		Function: gateway.FunctionDefinition{
			Name:        "write_file",
			Description: "Create a UTF-8 text file inside the workspace or overwrite an existing one. Paths are relative to the workspace root. Sensitive paths such as .env and private keys are not accessible. Parent directories are created automatically. Use edit_file to change part of an existing file instead of rewriting it.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"path": map[string]any{
						"type":        "string",
						"description": "Relative file path inside the workspace.",
					},
					"content": map[string]any{
						"type":        "string",
						"description": "Full text content of the file.",
					},
					"append": map[string]any{
						"type":        "boolean",
						"description": "Append content to the file instead of overwriting (creates the file if missing).",
					},
				},
				"required": []string{"path", "content"},
			},
		},
	}
}

type writeFileArgs struct {
	Path    string  `json:"path"`
	Content *string `json:"content"`
	Append  bool    `json:"append"`
}

func (t *WriteFile) Execute(ctx context.Context, raw json.RawMessage) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}

	var args writeFileArgs
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &args); err != nil {
			return "", fmt.Errorf("parse arguments: %w", err)
		}
	}
	args.Path = strings.TrimSpace(args.Path)
	if args.Path == "" {
		return "", fmt.Errorf("path is required")
	}
	if args.Content == nil {
		return "", fmt.Errorf("content is required (use an empty string for an empty file)")
	}
	content := *args.Content

	abs, rel, err := resolveWriteTarget(t.root, args.Path)
	if err != nil {
		return "", err
	}
	if sandbox.IsBlocked(rel) {
		return "", fmt.Errorf("access to %q is not allowed", rel)
	}

	if info, err := os.Stat(abs); err == nil && info.IsDir() {
		return "", fmt.Errorf("%q is a directory", rel)
	}

	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return "", fmt.Errorf("create parent directories for %q: %w", rel, err)
	}

	if len(content) > sandbox.MaxFileSize {
		return "", fmt.Errorf("content of %d bytes exceeds limit of %d bytes", len(content), sandbox.MaxFileSize)
	}

	data := []byte(content)
	if args.Append {
		existing, err := os.ReadFile(abs)
		if err != nil && !os.IsNotExist(err) {
			return "", fmt.Errorf("read %q: %w", rel, err)
		}
		if isBinary(existing) {
			return "", fmt.Errorf("file %q appears to be binary", rel)
		}
		data = append(existing, data...)
	}
	if len(data) > sandbox.MaxFileSize {
		return "", fmt.Errorf("resulting file would exceed limit of %d bytes", sandbox.MaxFileSize)
	}

	if err := os.WriteFile(abs, data, 0o644); err != nil {
		return "", fmt.Errorf("write %q: %w", rel, err)
	}

	verb := "Wrote"
	if args.Append {
		verb = "Appended to"
	}
	return fmt.Sprintf("%s %s (%d bytes)", verb, filepath.ToSlash(rel), len(data)), nil
}

// resolveWriteTarget проверяет путь для записи так же, как sandbox.Resolve, но допускает
// отсутствие файла: EvalSymlinks на несуществующем пути вернёт ошибку.
func resolveWriteTarget(root, userPath string) (string, string, error) {
	return sandbox.ResolveAllowMissing(root, userPath)
}
