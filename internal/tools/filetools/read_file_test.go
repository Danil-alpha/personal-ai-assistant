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

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestReadFile_Success(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "main.go"), "package main")

	tool := NewReadFile(root)
	got, err := tool.Execute(context.Background(), json.RawMessage(`{"path":"main.go"}`))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if got != "package main" {
		t.Fatalf("content = %q, want %q", got, "package main")
	}
}

func TestReadFile_LineRange(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "lines.txt"), "one\ntwo\nthree\nfour\n")

	tool := NewReadFile(root)
	got, err := tool.Execute(context.Background(), json.RawMessage(`{"path":"lines.txt","start_line":2,"end_line":3}`))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if want := "2: two\n3: three"; got != want {
		t.Fatalf("content = %q, want %q", got, want)
	}
}

func TestReadFile_LineRangeFromLargeFile(t *testing.T) {
	root := t.TempDir()
	content := strings.Repeat("ignored line\n", sandbox.MaxFileSize/len("ignored line\n")) + "target line\n"
	writeTestFile(t, filepath.Join(root, "large.txt"), content)

	tool := NewReadFile(root)
	startLine := strings.Count(content[:strings.Index(content, "target line")], "\n") + 1
	args, err := json.Marshal(map[string]any{"path": "large.txt", "start_line": startLine, "end_line": startLine})
	if err != nil {
		t.Fatalf("marshal args: %v", err)
	}
	got, err := tool.Execute(context.Background(), args)
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if want := fmt.Sprintf("%d: target line", startLine); got != want {
		t.Fatalf("content = %q, want %q", got, want)
	}
}

func TestReadFile_LineRangeRequiresBothBounds(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "lines.txt"), "one\ntwo")
	tool := NewReadFile(root)

	for _, args := range []string{
		`{"path":"lines.txt","start_line":1}`,
		`{"path":"lines.txt","end_line":1}`,
	} {
		if _, err := tool.Execute(context.Background(), json.RawMessage(args)); err == nil {
			t.Errorf("Execute(%s): expected error, got nil", args)
		}
	}
}

func TestReadFile_InvalidLineRanges(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "lines.txt"), "one\ntwo\nthree")
	tool := NewReadFile(root)

	for _, args := range []string{
		`{"path":"lines.txt","start_line":0,"end_line":1}`,
		`{"path":"lines.txt","start_line":3,"end_line":2}`,
		`{"path":"lines.txt","start_line":1,"end_line":201}`,
		`{"path":"lines.txt","start_line":4,"end_line":5}`,
	} {
		if _, err := tool.Execute(context.Background(), json.RawMessage(args)); err == nil {
			t.Errorf("Execute(%s): expected error, got nil", args)
		}
	}
}

func TestReadFile_BlockedFiles(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, ".env"), "SECRET=1")
	writeTestFile(t, filepath.Join(root, "id_rsa"), "key")

	tool := NewReadFile(root)
	for _, path := range []string{".env", "id_rsa"} {
		args, _ := json.Marshal(map[string]string{"path": path})
		if _, err := tool.Execute(context.Background(), args); err == nil {
			t.Errorf("read_file(%q): expected error, got nil", path)
		}
	}
}

func TestReadFile_Directory(t *testing.T) {
	tool := NewReadFile(t.TempDir())
	if _, err := tool.Execute(context.Background(), json.RawMessage(`{"path":"."}`)); err == nil {
		t.Fatal("read_file on directory: expected error, got nil")
	}
}

func TestReadFile_TooLarge(t *testing.T) {
	root := t.TempDir()
	big := strings.Repeat("a", sandbox.MaxFileSize+1)
	writeTestFile(t, filepath.Join(root, "big.txt"), big)

	tool := NewReadFile(root)
	if _, err := tool.Execute(context.Background(), json.RawMessage(`{"path":"big.txt"}`)); err == nil {
		t.Fatal("read_file on large file: expected error, got nil")
	}
}

func TestReadFile_Binary(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "bin.dat"), []byte{0x00, 0x01, 0x02}, 0o600); err != nil {
		t.Fatalf("write binary: %v", err)
	}

	tool := NewReadFile(root)
	if _, err := tool.Execute(context.Background(), json.RawMessage(`{"path":"bin.dat"}`)); err == nil {
		t.Fatal("read_file on binary file: expected error, got nil")
	}
}

func TestReadFile_MissingPath(t *testing.T) {
	tool := NewReadFile(t.TempDir())
	if _, err := tool.Execute(context.Background(), json.RawMessage(`{}`)); err == nil {
		t.Fatal("read_file without path: expected error, got nil")
	}
}

func TestReadFile_NotFound(t *testing.T) {
	tool := NewReadFile(t.TempDir())
	if _, err := tool.Execute(context.Background(), json.RawMessage(`{"path":"missing.txt"}`)); err == nil {
		t.Fatal("read_file on missing file: expected error, got nil")
	}
}

func TestReadFile_InvalidArguments(t *testing.T) {
	tool := NewReadFile(t.TempDir())
	if _, err := tool.Execute(context.Background(), json.RawMessage(`not-json`)); err == nil {
		t.Fatal("read_file with invalid arguments: expected error, got nil")
	}
}

func TestReadFile_Definition(t *testing.T) {
	tool := NewReadFile(t.TempDir())
	def := tool.Definition()

	if def.Type != "function" {
		t.Fatalf("type = %q, want function", def.Type)
	}
	if def.Function.Name != "read_file" {
		t.Fatalf("name = %q, want read_file", def.Function.Name)
	}
	if _, ok := def.Function.Parameters["properties"]; !ok {
		t.Fatal("parameters are missing properties")
	}
}
