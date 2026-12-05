package filetools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"personal-ai-assistant/internal/gateway"
	"personal-ai-assistant/internal/tools/sandbox"
)

const (
	maxSearchFiles     = 2000
	maxSearchFileSize  = 2 * 1024 * 1024
	maxSearchMatches   = 100
	maxSearchLineRunes = 500
)

var errSearchLimitReached = errors.New("search limit reached")

type SearchFiles struct {
	root string
}

func NewSearchFiles(root string) *SearchFiles {
	return &SearchFiles{root: root}
}

func (t *SearchFiles) Name() string {
	return "search_files"
}

func (t *SearchFiles) Definition() gateway.ToolDefinition {
	return gateway.ToolDefinition{
		Type: "function",
		Function: gateway.FunctionDefinition{
			Name:        "search_files",
			Description: "Recursively search text files in the workspace for a literal string or regular expression. Sensitive files and directories are always skipped. Git-ignored and generated paths are skipped by default; an explicitly selected ignored path can be searched, or include_ignored can include ignored/generated paths.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"query": map[string]any{
						"type":        "string",
						"description": "Text to find. Interpreted as a regular expression only when use_regex is true.",
					},
					"use_regex": map[string]any{
						"type":        "boolean",
						"description": "Interpret query as a regular expression (Go RE2 syntax; default false).",
					},
					"path": map[string]any{
						"type":        "string",
						"description": "Optional relative file or directory path to search (default '.').",
					},
					"case_sensitive": map[string]any{
						"type":        "boolean",
						"description": "Whether the search is case-sensitive for both literal and regex queries (default false).",
					},
					"include_ignored": map[string]any{
						"type":        "boolean",
						"description": "Include .gitignore and generated paths when searching the selected path (default false). Does not bypass sensitive-path or workspace restrictions.",
					},
				},
				"required": []string{"query"},
			},
		},
	}
}

type searchFilesArgs struct {
	Query          string `json:"query"`
	Path           string `json:"path"`
	CaseSensitive  bool   `json:"case_sensitive"`
	UseRegex       bool   `json:"use_regex"`
	IncludeIgnored bool   `json:"include_ignored"`
}

type searchMatch struct {
	path string
	line int
	text string
}

func (t *SearchFiles) Execute(ctx context.Context, raw json.RawMessage) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}

	var args searchFilesArgs
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &args); err != nil {
			return "", fmt.Errorf("parse arguments: %w", err)
		}
	}
	args.Query = strings.TrimSpace(args.Query)
	if args.Query == "" {
		return "", fmt.Errorf("query is required")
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

	needle := args.Query
	var pattern *regexp.Regexp
	if args.UseRegex {
		if !args.CaseSensitive {
			needle = "(?i)" + needle
		}
		pattern, err = regexp.Compile(needle)
		if err != nil {
			return "", fmt.Errorf("invalid regular expression: %w", err)
		}
	} else if !args.CaseSensitive {
		needle = strings.ToLower(needle)
	}

	ignoreMatcher := newGitIgnoreMatcher(t.root)
	ignoredTarget, err := ignoreMatcher.ignored(rel, info.IsDir(), rel, args.IncludeIgnored)
	if err != nil {
		return "", err
	}
	if ignoredTarget {
		return "No matches found.", nil
	}

	var matches []searchMatch
	filesScanned := 0
	filesSkipped := 0
	truncated := false

	searchFile := func(path, relative string) error {
		if sandbox.IsBlocked(relative) {
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		fileInfo, err := os.Stat(path)
		if err != nil {
			return nil
		}
		if !fileInfo.Mode().IsRegular() {
			return nil
		}
		if fileInfo.Size() > maxSearchFileSize {
			filesSkipped++
			return nil
		}

		data, err := os.ReadFile(path)
		if err != nil {
			filesSkipped++
			return nil
		}
		if isBinary(data) || !utf8.Valid(data) {
			filesSkipped++
			return nil
		}

		for lineNumber, line := range strings.Split(string(data), "\n") {
			if err := ctx.Err(); err != nil {
				return err
			}
			candidate := line
			matched := false
			if pattern != nil {
				matched = pattern.MatchString(candidate)
			} else {
				if !args.CaseSensitive {
					candidate = strings.ToLower(candidate)
				}
				matched = strings.Contains(candidate, needle)
			}
			if !matched {
				continue
			}
			if len(matches) == maxSearchMatches {
				truncated = true
				return errSearchLimitReached
			}
			matches = append(matches, searchMatch{
				path: filepath.ToSlash(relative),
				line: lineNumber + 1,
				text: truncateRunes(strings.TrimSpace(line), maxSearchLineRunes),
			})
		}
		return nil
	}

	if !info.IsDir() {
		if err := searchFile(abs, rel); err != nil {
			return "", err
		}
	} else {
		err = filepath.WalkDir(abs, func(path string, entry fs.DirEntry, walkErr error) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			if walkErr != nil {
				if entry != nil && entry.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if path == abs {
				return nil
			}

			relative, err := filepath.Rel(t.root, path)
			if err != nil {
				return err
			}
			if sandbox.IsBlocked(relative) {
				if entry.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			ignored, err := ignoreMatcher.ignored(relative, entry.IsDir(), rel, args.IncludeIgnored)
			if err != nil {
				return err
			}
			if ignored {
				if entry.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if entry.IsDir() {
				return nil
			}
			if entry.Type()&os.ModeSymlink != 0 {
				return nil
			}

			if filesScanned >= maxSearchFiles {
				truncated = true
				return errSearchLimitReached
			}
			filesScanned++
			return searchFile(path, relative)
		})
		if err != nil && !errors.Is(err, errSearchLimitReached) {
			return "", fmt.Errorf("walk workspace: %w", err)
		}
	}

	if len(matches) == 0 {
		return "No matches found.", nil
	}

	sort.Slice(matches, func(i, j int) bool {
		if matches[i].path != matches[j].path {
			return matches[i].path < matches[j].path
		}
		return matches[i].line < matches[j].line
	})

	var out strings.Builder
	for _, match := range matches {
		fmt.Fprintf(&out, "%s:%d: %s\n", match.path, match.line, match.text)
	}
	if truncated {
		out.WriteString("... results truncated by search limits\n")
	}
	if filesSkipped > 0 {
		fmt.Fprintf(&out, "... skipped %d unreadable, binary, or oversized files\n", filesSkipped)
	}
	return strings.TrimRight(out.String(), "\n"), nil
}

func truncateRunes(value string, max int) string {
	runes := []rune(value)
	if len(runes) <= max {
		return value
	}
	return string(runes[:max]) + "…"
}
