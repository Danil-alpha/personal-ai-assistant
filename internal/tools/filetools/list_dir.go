package filetools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"personal-ai-assistant/internal/gateway"
	"personal-ai-assistant/internal/tools/sandbox"
)

type ListDir struct {
	root string
}

func NewListDir(root string) *ListDir {
	return &ListDir{root: root}
}

func (t *ListDir) Name() string {
	return "list_dir"
}

func (t *ListDir) Definition() gateway.ToolDefinition {
	return gateway.ToolDefinition{
		Type: "function",
		Function: gateway.FunctionDefinition{
			Name:        "list_dir",
			Description: "List files and directories inside the workspace. Paths are relative to the workspace root. Sensitive entries such as .env and .git are hidden.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"path": map[string]any{
						"type":        "string",
						"description": "Relative directory path (default '.').",
					},
				},
			},
		},
	}
}

type listDirArgs struct {
	Path string `json:"path"`
}

type dirEntry struct {
	name  string
	isDir bool
	size  int64
}

func (t *ListDir) Execute(ctx context.Context, raw json.RawMessage) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}

	var args listDirArgs
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &args); err != nil {
			return "", fmt.Errorf("parse arguments: %w", err)
		}
	}
	args.Path = strings.TrimSpace(args.Path)
	if args.Path == "" {
		args.Path = "."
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
	if !info.IsDir() {
		return "", fmt.Errorf("%q is not a directory; use read_file", rel)
	}

	entries, err := os.ReadDir(abs)
	if err != nil {
		return "", err
	}

	items := make([]dirEntry, 0, len(entries))
	for _, entry := range entries {
		childRel := entry.Name()
		if rel != "." {
			childRel = filepath.Join(rel, entry.Name())
		}
		if sandbox.IsBlocked(childRel) {
			continue
		}

		size := int64(0)
		if fi, err := entry.Info(); err == nil {
			size = fi.Size()
		}
		items = append(items, dirEntry{
			name:  entry.Name(),
			isDir: entry.IsDir(),
			size:  size,
		})
	}

	sort.Slice(items, func(i, j int) bool {
		if items[i].isDir != items[j].isDir {
			return items[i].isDir
		}
		return strings.ToLower(items[i].name) < strings.ToLower(items[j].name)
	})

	truncated := 0
	if len(items) > sandbox.MaxDirEntries {
		truncated = len(items) - sandbox.MaxDirEntries
		items = items[:sandbox.MaxDirEntries]
	}

	if len(items) == 0 {
		return "(empty directory)", nil
	}

	var out strings.Builder
	for _, item := range items {
		if item.isDir {
			fmt.Fprintf(&out, "dir  %s/\n", item.name)
		} else {
			fmt.Fprintf(&out, "file %s (%d bytes)\n", item.name, item.size)
		}
	}
	if truncated > 0 {
		fmt.Fprintf(&out, "... (%d more entries not shown)\n", truncated)
	}

	return strings.TrimRight(out.String(), "\n"), nil
}
