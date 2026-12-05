package filetools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSearchFiles_FindsLiteralMatchesRecursively(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatalf("mkdir sub: %v", err)
	}
	writeTestFile(t, filepath.Join(root, "main.go"), "package main\nvar answer = 42\n")
	writeTestFile(t, filepath.Join(root, "sub", "notes.txt"), "answer is here\n")

	tool := NewSearchFiles(root)
	out, err := tool.Execute(context.Background(), json.RawMessage(`{"query":"answer"}`))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	for _, want := range []string{"main.go:2: var answer = 42", "sub/notes.txt:1: answer is here"} {
		if !strings.Contains(out, want) {
			t.Errorf("output %q missing %q", out, want)
		}
	}
}

func TestSearchFiles_CaseInsensitiveByDefault(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "a.txt"), "Needle\n")

	tool := NewSearchFiles(root)
	out, err := tool.Execute(context.Background(), json.RawMessage(`{"query":"needle"}`))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if !strings.Contains(out, "a.txt:1: Needle") {
		t.Fatalf("output = %q, want case-insensitive match", out)
	}
}

func TestSearchFiles_CaseSensitive(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "a.txt"), "Needle\nneedle\n")

	tool := NewSearchFiles(root)
	out, err := tool.Execute(context.Background(), json.RawMessage(`{"query":"Needle","case_sensitive":true}`))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if strings.Contains(out, "a.txt:2:") || !strings.Contains(out, "a.txt:1:") {
		t.Fatalf("unexpected case-sensitive results: %q", out)
	}
}

func TestSearchFiles_Regex(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "main.go"), "func alpha() {}\nfunc beta() {}\nvar alphaValue = 1\n")

	tool := NewSearchFiles(root)
	out, err := tool.Execute(context.Background(), json.RawMessage(`{"query":"^func \\w+\\(\\)","use_regex":true}`))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	for _, want := range []string{"main.go:1: func alpha() {}", "main.go:2: func beta() {}"} {
		if !strings.Contains(out, want) {
			t.Errorf("output %q missing %q", out, want)
		}
	}
	if strings.Contains(out, "alphaValue") {
		t.Errorf("regex matched unexpected line: %q", out)
	}
}

func TestSearchFiles_RegexCaseInsensitiveByDefault(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "a.txt"), "NEEDLE\nneedle\n")

	tool := NewSearchFiles(root)
	out, err := tool.Execute(context.Background(), json.RawMessage(`{"query":"needle","use_regex":true}`))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if !strings.Contains(out, "a.txt:1:") || !strings.Contains(out, "a.txt:2:") {
		t.Fatalf("regex should be case-insensitive by default: %q", out)
	}
}

func TestSearchFiles_RegexCaseSensitive(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "a.txt"), "NEEDLE\nneedle\n")

	tool := NewSearchFiles(root)
	out, err := tool.Execute(context.Background(), json.RawMessage(`{"query":"needle","use_regex":true,"case_sensitive":true}`))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if strings.Contains(out, "a.txt:1:") || !strings.Contains(out, "a.txt:2:") {
		t.Fatalf("unexpected case-sensitive regex results: %q", out)
	}
}

func TestSearchFiles_InvalidRegex(t *testing.T) {
	tool := NewSearchFiles(t.TempDir())
	if _, err := tool.Execute(context.Background(), json.RawMessage(`{"query":"[","use_regex":true}`)); err == nil {
		t.Fatal("invalid regex: expected error, got nil")
	}
}

func TestSearchFiles_RegexMetacharactersAreLiteralByDefault(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "a.txt"), "a.b\naXb\n")

	tool := NewSearchFiles(root)
	out, err := tool.Execute(context.Background(), json.RawMessage(`{"query":"a.b"}`))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if !strings.Contains(out, "a.txt:1: a.b") || strings.Contains(out, "a.txt:2:") {
		t.Fatalf("query should remain literal by default: %q", out)
	}
}

func TestSearchFiles_ScopedToPath(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "one"), 0o755); err != nil {
		t.Fatalf("mkdir one: %v", err)
	}
	if err := os.Mkdir(filepath.Join(root, "two"), 0o755); err != nil {
		t.Fatalf("mkdir two: %v", err)
	}
	writeTestFile(t, filepath.Join(root, "one", "a.txt"), "needle\n")
	writeTestFile(t, filepath.Join(root, "two", "b.txt"), "needle\n")

	tool := NewSearchFiles(root)
	out, err := tool.Execute(context.Background(), json.RawMessage(`{"query":"needle","path":"one"}`))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if !strings.Contains(out, "one/a.txt:1:") || strings.Contains(out, "two/b.txt") {
		t.Fatalf("unexpected scoped results: %q", out)
	}
}

func TestSearchFiles_SingleFile(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "a.txt"), "needle\nother\n")

	tool := NewSearchFiles(root)
	out, err := tool.Execute(context.Background(), json.RawMessage(`{"query":"needle","path":"a.txt"}`))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if !strings.Contains(out, "a.txt:1: needle") {
		t.Fatalf("output = %q", out)
	}
}

func TestSearchFiles_SkipsBlockedPaths(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatalf("mkdir .git: %v", err)
	}
	writeTestFile(t, filepath.Join(root, ".env"), "needle secret")
	writeTestFile(t, filepath.Join(root, ".git", "config"), "needle secret")
	writeTestFile(t, filepath.Join(root, "visible.txt"), "needle visible")

	tool := NewSearchFiles(root)
	out, err := tool.Execute(context.Background(), json.RawMessage(`{"query":"needle"}`))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if strings.Contains(out, ".env") || strings.Contains(out, ".git") || strings.Contains(out, "secret") {
		t.Fatalf("output includes blocked content: %q", out)
	}
	if !strings.Contains(out, "visible.txt") {
		t.Fatalf("output missing visible match: %q", out)
	}
}

func TestSearchFiles_RejectsBlockedPath(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatalf("mkdir .git: %v", err)
	}

	tool := NewSearchFiles(root)
	if _, err := tool.Execute(context.Background(), json.RawMessage(`{"query":"needle","path":".git"}`)); err == nil {
		t.Fatal("search in blocked path: expected error, got nil")
	}
}

func TestSearchFiles_NoMatches(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "a.txt"), "other")

	tool := NewSearchFiles(root)
	out, err := tool.Execute(context.Background(), json.RawMessage(`{"query":"needle"}`))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if out != "No matches found." {
		t.Fatalf("output = %q, want no matches message", out)
	}
}

func TestSearchFiles_RequiresQuery(t *testing.T) {
	tool := NewSearchFiles(t.TempDir())
	for _, raw := range []string{`{}`, `{"query":"  "}`, `not-json`} {
		if _, err := tool.Execute(context.Background(), json.RawMessage(raw)); err == nil {
			t.Errorf("Execute(%q): expected error, got nil", raw)
		}
	}
}

func TestSearchFiles_SkipsBinaryAndLargeFiles(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "binary.dat"), []byte{'n', 'e', 'e', 'd', 'l', 'e', 0}, 0o600); err != nil {
		t.Fatalf("write binary: %v", err)
	}
	large := strings.Repeat("x", maxSearchFileSize+1)
	writeTestFile(t, filepath.Join(root, "large.txt"), large)
	writeTestFile(t, filepath.Join(root, "visible.txt"), "needle visible")

	tool := NewSearchFiles(root)
	out, err := tool.Execute(context.Background(), json.RawMessage(`{"query":"needle"}`))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if strings.Contains(out, "binary.dat") || strings.Contains(out, "large.txt") {
		t.Fatalf("output includes skipped files: %q", out)
	}
	if !strings.Contains(out, "visible.txt") || !strings.Contains(out, "skipped 2") {
		t.Fatalf("output missing visible match or skipped count: %q", out)
	}
}

func TestSearchFiles_TruncatesMatches(t *testing.T) {
	root := t.TempDir()
	var content strings.Builder
	for i := 0; i < maxSearchMatches+10; i++ {
		fmt.Fprintln(&content, "needle")
	}
	writeTestFile(t, filepath.Join(root, "many.txt"), content.String())

	tool := NewSearchFiles(root)
	out, err := tool.Execute(context.Background(), json.RawMessage(`{"query":"needle"}`))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if !strings.Contains(out, "results truncated") {
		t.Fatalf("output should report truncation: %q", out)
	}
	if strings.Count(out, "many.txt:") != maxSearchMatches {
		t.Fatalf("got %d results, want %d", strings.Count(out, "many.txt:"), maxSearchMatches)
	}
}

func TestSearchFiles_TruncatesLongLines(t *testing.T) {
	root := t.TempDir()
	line := "needle " + strings.Repeat("x", maxSearchLineRunes+20)
	writeTestFile(t, filepath.Join(root, "long.txt"), line)

	tool := NewSearchFiles(root)
	out, err := tool.Execute(context.Background(), json.RawMessage(`{"query":"needle"}`))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if !strings.Contains(out, "…") {
		t.Fatalf("output should truncate long line: %q", out)
	}
}

func TestSearchFiles_RejectsTraversal(t *testing.T) {
	root := t.TempDir()
	tool := NewSearchFiles(root)
	if _, err := tool.Execute(context.Background(), json.RawMessage(`{"query":"x","path":"../"}`)); err == nil {
		t.Fatal("search traversal: expected error, got nil")
	}
}

func TestSearchFiles_AlreadyCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	tool := NewSearchFiles(t.TempDir())
	if _, err := tool.Execute(ctx, json.RawMessage(`{"query":"x"}`)); err == nil {
		t.Fatal("search with canceled context: expected error, got nil")
	}
}

func TestSearchFiles_Definition(t *testing.T) {
	tool := NewSearchFiles(t.TempDir())
	def := tool.Definition()
	if def.Type != "function" {
		t.Fatalf("type = %q, want function", def.Type)
	}
	if def.Function.Name != "search_files" {
		t.Fatalf("name = %q, want search_files", def.Function.Name)
	}
	if _, ok := def.Function.Parameters["properties"]; !ok {
		t.Fatal("parameters are missing properties")
	}
}
