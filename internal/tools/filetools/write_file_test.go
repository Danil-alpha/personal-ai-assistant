package filetools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"personal-ai-assistant/internal/tools/sandbox"
)

func TestWriteFile_CreatesFileWithParentDirs(t *testing.T) {
	root := t.TempDir()

	tool := NewWriteFile(root)
	out, err := tool.Execute(context.Background(), json.RawMessage(`{"path":"docs/guide.md","content":"# Guide\n"}`))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if !strings.Contains(out, "Wrote docs/guide.md") {
		t.Fatalf("output = %q", out)
	}

	data, err := os.ReadFile(filepath.Join(root, "docs", "guide.md"))
	if err != nil {
		t.Fatalf("read created file: %v", err)
	}
	if string(data) != "# Guide\n" {
		t.Fatalf("content = %q", data)
	}
}

func TestWriteFile_Append(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "log.txt"), "one\n")

	tool := NewWriteFile(root)
	if _, err := tool.Execute(context.Background(), json.RawMessage(`{"path":"log.txt","content":"two\n","append":true}`)); err != nil {
		t.Fatalf("Execute: %v", err)
	}

	data, _ := os.ReadFile(filepath.Join(root, "log.txt"))
	if string(data) != "one\ntwo\n" {
		t.Fatalf("content = %q", data)
	}
}

func TestWriteFile_RejectsBlockedPath(t *testing.T) {
	tool := NewWriteFile(t.TempDir())
	for _, path := range []string{".env", "config/.env.production", "id_rsa"} {
		args, _ := json.Marshal(map[string]string{"path": path, "content": "x"})
		if _, err := tool.Execute(context.Background(), args); err == nil {
			t.Errorf("write_file(%q): expected error, got nil", path)
		}
	}
}

func TestWriteFile_RejectsTraversal(t *testing.T) {
	tool := NewWriteFile(t.TempDir())
	args, _ := json.Marshal(map[string]string{"path": "../outside.txt", "content": "x"})
	if _, err := tool.Execute(context.Background(), args); err == nil {
		t.Fatal("write_file outside workspace: expected error, got nil")
	}
}

func TestWriteFile_RejectsDirectory(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	tool := NewWriteFile(root)
	args, _ := json.Marshal(map[string]string{"path": "sub", "content": "x"})
	if _, err := tool.Execute(context.Background(), args); err == nil {
		t.Fatal("write_file on directory: expected error, got nil")
	}
}

func TestWriteFile_RejectsOversizedContent(t *testing.T) {
	tool := NewWriteFile(t.TempDir())
	args, _ := json.Marshal(map[string]string{"path": "big.txt", "content": strings.Repeat("x", sandbox.MaxFileSize+1)})
	if _, err := tool.Execute(context.Background(), args); err == nil {
		t.Fatal("write_file oversized: expected error, got nil")
	}
}

func TestWriteFile_RequiresPathAndContent(t *testing.T) {
	tool := NewWriteFile(t.TempDir())
	for _, raw := range []string{`{}`, `{"path":"a.txt"}`, `{"content":"x"}`, `not-json`} {
		if _, err := tool.Execute(context.Background(), json.RawMessage(raw)); err == nil {
			t.Errorf("Execute(%s): expected error, got nil", raw)
		}
	}
}

func TestWriteFile_Definition(t *testing.T) {
	tool := NewWriteFile(t.TempDir())
	def := tool.Definition()
	if def.Function.Name != "write_file" {
		t.Fatalf("name = %q", def.Function.Name)
	}
	if _, ok := def.Function.Parameters["properties"]; !ok {
		t.Fatal("parameters are missing properties")
	}
}
