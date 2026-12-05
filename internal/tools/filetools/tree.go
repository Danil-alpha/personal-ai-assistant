package filetools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"personal-ai-assistant/internal/gateway"
	"personal-ai-assistant/internal/tools/sandbox"
)

const (
	maxTreeDepth     = 6
	defaultTreeDepth = 3
	maxTreeEntries   = 500
	maxTreeOutput    = 64 * 1024
)

type Tree struct {
	root string
}

func NewTree(root string) *Tree {
	return &Tree{root: root}
}

func (t *Tree) Name() string {
	return "tree"
}

func (t *Tree) Definition() gateway.ToolDefinition {
	return gateway.ToolDefinition{
		Type: "function",
		Function: gateway.FunctionDefinition{
			Name:        "tree",
			Description: "Show the directory structure of the workspace (or of one subdirectory) as an indented tree. Directories are listed before files; .git, .env and other sensitive entries are hidden; git-ignored and generated directories such as node_modules are skipped by default. Use it to get an overview before reading or editing files.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"path": map[string]any{
						"type":        "string",
						"description": "Relative directory path to start from (default '.').",
					},
					"depth": map[string]any{
						"type":        "integer",
						"minimum":     1,
						"maximum":     maxTreeDepth,
						"description": fmt.Sprintf("Maximum nesting depth to show (1..%d, default %d).", maxTreeDepth, defaultTreeDepth),
					},
					"include_ignored": map[string]any{
						"type":        "boolean",
						"description": "Include git-ignored and generated paths such as node_modules (default false).",
					},
				},
			},
		},
	}
}

type treeArgs struct {
	Path           string `json:"path"`
	Depth          int    `json:"depth"`
	IncludeIgnored bool   `json:"include_ignored"`
}

func (t *Tree) Execute(ctx context.Context, raw json.RawMessage) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}

	var args treeArgs
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &args); err != nil {
			return "", fmt.Errorf("parse arguments: %w", err)
		}
	}
	args.Path = strings.TrimSpace(args.Path)
	if args.Path == "" {
		args.Path = "."
	}
	if args.Depth == 0 {
		args.Depth = defaultTreeDepth
	}
	if args.Depth < 1 || args.Depth > maxTreeDepth {
		return "", fmt.Errorf("depth must be between 1 and %d", maxTreeDepth)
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

	matcher := newGitIgnoreMatcher(t.root)

	var out strings.Builder
	shown := 0
	skipped := 0
	truncated := false

	var walk func(dirAbs, dirRel string, depth int, prefix string) error
	walk = func(dirAbs, dirRel string, depth int, prefix string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		entries, err := os.ReadDir(dirAbs)
		if err != nil {
			skipped++
			return nil
		}

		type child struct {
			entry fs.DirEntry
			rel   string
		}
		children := make([]child, 0, len(entries))
		for _, entry := range entries {
			childRel := entry.Name()
			if dirRel != "." {
				childRel = filepath.Join(dirRel, entry.Name())
			}
			if sandbox.IsBlocked(childRel) {
				continue
			}
			if !args.IncludeIgnored {
				ignored, err := matcher.ignored(childRel, entry.IsDir(), dirRel, false)
				if err != nil {
					return err
				}
				if ignored {
					if entry.IsDir() {
						skipped += 1 // счётчик пропущенных каталогов
					}
					continue
				}
			}
			children = append(children, child{entry: entry, rel: childRel})
		}

		sort.Slice(children, func(i, j int) bool {
			di, dj := children[i].entry.IsDir(), children[j].entry.IsDir()
			if di != dj {
				return di
			}
			return strings.ToLower(children[i].entry.Name()) < strings.ToLower(children[j].entry.Name())
		})

		for i, c := range children {
			last := i == len(children)-1
			connector := "├── "
			if last {
				connector = "└── "
			}
			name := c.entry.Name()
			if c.entry.IsDir() {
				name += "/"
			}

			if shown >= maxTreeEntries {
				truncated = true
				return errTreeLimit
			}
			shown++
			fmt.Fprintf(&out, "%s%s%s\n", prefix, connector, name)
			if out.Len() > maxTreeOutput {
				truncated = true
				return errTreeLimit
			}

			if c.entry.IsDir() && depth < args.Depth {
				childPrefix := prefix + "│   "
				if last {
					childPrefix = prefix + "    "
				}
				if err := walk(filepath.Join(dirAbs, c.entry.Name()), c.rel, depth+1, childPrefix); err != nil {
					return err
				}
			}
		}
		return nil
	}

	err = walk(abs, rel, 1, "")
	if err != nil && !errors.Is(err, errTreeLimit) {
		return "", err
	}

	if out.Len() == 0 {
		return "(empty directory)", nil
	}
	result := filepath.ToSlash(rel) + "/\n" + strings.TrimRight(out.String(), "\n")
	if skipped > 0 {
		result += fmt.Sprintf("\n... %d ignored or unreadable directories not shown", skipped)
	}
	if truncated {
		result += "\n... output truncated by tree limits"
	}
	return result, nil
}

var errTreeLimit = fmt.Errorf("tree limit reached")
