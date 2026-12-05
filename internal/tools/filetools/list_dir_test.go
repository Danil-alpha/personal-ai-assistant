package filetools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"personal-ai-assistant/internal/tools/sandbox"
)

func TestListDir_Success(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatalf("mkdir sub: %v", err)
	}
	writeTestFile(t, filepath.Join(root, "a.txt"), "hi")

	tool := NewListDir(root)
	out, err := tool.Execute(context.Background(), json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}

	if !strings.Contains(out, "dir  sub/") {
		t.Errorf("output missing directory: %q", out)
	}
	if !strings.Contains(out, "file a.txt (2 bytes)") {
		t.Errorf("output missing file: %q", out)
	}
	if strings.Index(out, "dir  sub/") > strings.Index(out, "file a.txt") {
		t.Errorf("directories should be listed first: %q", out)
	}
}

func TestListDir_DefaultPath(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "a.txt"), "hi")

	tool := NewListDir(root)
	for _, args := range [][]byte{nil, json.RawMessage(`{}`), json.RawMessage(`{"path":""}`)} {
		out, err := tool.Execute(context.Background(), args)
		if err != nil {
			t.Fatalf("Execute(%s): %v", args, err)
		}
		if !strings.Contains(out, "a.txt") {
			t.Fatalf("output missing a.txt: %q", out)
		}
	}
}

func TestListDir_HidesBlockedEntries(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "visible.txt"), "ok")
	writeTestFile(t, filepath.Join(root, ".env"), "SECRET=1")
	if err := os.Mkdir(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatalf("mkdir .git: %v", err)
	}

	tool := NewListDir(root)
	out, err := tool.Execute(context.Background(), json.RawMessage(`{"path":"."}`))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}

	if strings.Contains(out, ".env") {
		t.Errorf("output should not contain .env: %q", out)
	}
	if strings.Contains(out, "dir  .git/") {
		t.Errorf("output should not contain .git: %q", out)
	}
	if !strings.Contains(out, "visible.txt") {
		t.Errorf("output missing visible.txt: %q", out)
	}
}

func TestListDir_BlockedPath(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatalf("mkdir .git: %v", err)
	}

	tool := NewListDir(root)
	if _, err := tool.Execute(context.Background(), json.RawMessage(`{"path":".git"}`)); err == nil {
		t.Fatal("list_dir on blocked path: expected error, got nil")
	}
}

func TestListDir_NotADirectory(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "a.txt"), "hi")

	tool := NewListDir(root)
	if _, err := tool.Execute(context.Background(), json.RawMessage(`{"path":"a.txt"}`)); err == nil {
		t.Fatal("list_dir on file: expected error, got nil")
	}
}

func TestListDir_EmptyDirectory(t *testing.T) {
	tool := NewListDir(t.TempDir())
	out, err := tool.Execute(context.Background(), json.RawMessage(`{"path":"."}`))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if out != "(empty directory)" {
		t.Fatalf("output = %q, want (empty directory)", out)
	}
}

func TestListDir_InvalidArguments(t *testing.T) {
	tool := NewListDir(t.TempDir())
	if _, err := tool.Execute(context.Background(), json.RawMessage(`not-json`)); err == nil {
		t.Fatal("list_dir with invalid arguments: expected error, got nil")
	}
}

func TestListDir_TruncatesLargeDirectory(t *testing.T) {
	root := t.TempDir()
	for i := 0; i < sandbox.MaxDirEntries+5; i++ {
		name := fmt.Sprintf("f%04d.txt", i)
		writeTestFile(t, filepath.Join(root, name), "x")
	}

	tool := NewListDir(root)
	out, err := tool.Execute(context.Background(), json.RawMessage(`{"path":"."}`))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if !strings.Contains(out, "more entries not shown") {
		t.Fatalf("output should mention truncation: %q", out)
	}
}

func TestListDir_Definition(t *testing.T) {
	tool := NewListDir(t.TempDir())
	def := tool.Definition()

	if def.Type != "function" {
		t.Fatalf("type = %q, want function", def.Type)
	}
	if def.Function.Name != "list_dir" {
		t.Fatalf("name = %q, want list_dir", def.Function.Name)
	}
	if _, ok := def.Function.Parameters["properties"]; !ok {
		t.Fatal("parameters are missing properties")
	}
}
