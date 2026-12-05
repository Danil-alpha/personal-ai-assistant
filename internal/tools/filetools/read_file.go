package filetools

import (
	"bufio"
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
			Description: "Read a UTF-8 text file inside the workspace. Paths are relative to the workspace root. Sensitive files such as .env and private keys are not accessible. Optional 1-based inclusive start_line and end_line select a range of at most 200 lines; if omitted, the whole file is read.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"path": map[string]any{
						"type":        "string",
						"description": "Relative file path inside the workspace.",
					},
					"start_line": map[string]any{
						"type":        "integer",
						"minimum":     1,
						"description": "Optional 1-based first line to read; requires end_line.",
					},
					"end_line": map[string]any{
						"type":        "integer",
						"minimum":     1,
						"description": "Optional 1-based last line to read, inclusive; requires start_line.",
					},
				},
				"required": []string{"path"},
			},
		},
	}
}

type readFileArgs struct {
	Path      string `json:"path"`
	StartLine *int   `json:"start_line"`
	EndLine   *int   `json:"end_line"`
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
	if args.StartLine != nil || args.EndLine != nil {
		if args.StartLine == nil || args.EndLine == nil {
			return "", fmt.Errorf("start_line and end_line must be provided together")
		}
		if *args.StartLine < 1 || *args.EndLine < *args.StartLine {
			return "", fmt.Errorf("line range must satisfy 1 <= start_line <= end_line")
		}
		if *args.EndLine-*args.StartLine+1 > maxRangeLines {
			return "", fmt.Errorf("line range exceeds limit of %d lines", maxRangeLines)
		}
		return readLineRange(abs, rel, *args.StartLine, *args.EndLine)
	}

	if info.Size() > sandbox.MaxFileSize {
		return "", fmt.Errorf("file %q is too large (%d bytes, limit %d); request a line range", rel, info.Size(), sandbox.MaxFileSize)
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

const maxRangeLines = 200

func readLineRange(path, rel string, start, end int) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 64*1024), sandbox.MaxFileSize+1)

	var out strings.Builder
	for lineNumber := 1; lineNumber <= end; lineNumber++ {
		if !scanner.Scan() {
			if err := scanner.Err(); err != nil {
				if err == bufio.ErrTooLong {
					return "", fmt.Errorf("line %d in %q exceeds the maximum supported line size", lineNumber, rel)
				}
				return "", fmt.Errorf("read %q: %w", rel, err)
			}
			if lineNumber < start {
				return "", fmt.Errorf("line range starts at %d, but %q has only %d lines", start, rel, lineNumber-1)
			}
			break
		}

		line := scanner.Bytes()
		if isBinary(line) {
			return "", fmt.Errorf("file %q appears to be binary", rel)
		}
		if lineNumber < start {
			continue
		}
		if out.Len()+len(line)+1 > sandbox.MaxFileSize {
			return "", fmt.Errorf("requested range exceeds output limit of %d bytes", sandbox.MaxFileSize)
		}
		fmt.Fprintf(&out, "%d: %s\n", lineNumber, line)
	}

	if err := scanner.Err(); err != nil {
		if err == bufio.ErrTooLong {
			return "", fmt.Errorf("line in %q exceeds the maximum supported line size", rel)
		}
		return "", fmt.Errorf("read %q: %w", rel, err)
	}
	if out.Len() == 0 {
		return "", fmt.Errorf("line range starts at %d, but %q is empty", start, rel)
	}
	return strings.TrimSuffix(out.String(), "\n"), nil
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
