package filetools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEditFile_ReplacesUniqueFragment(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "main.go"), "package main\n\nfunc hello() {}\n")

	tool := NewEditFile(root)
	args, _ := json.Marshal(map[string]string{
		"path":     "main.go",
		"old_text": "func hello() {}",
		"new_text": "func hello() string { return \"hi\" }",
	})
	out, err := tool.Execute(context.Background(), args)
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if !strings.Contains(out, "Edited main.go") {
		t.Fatalf("output = %q", out)
	}

	data, _ := os.ReadFile(filepath.Join(root, "main.go"))
	want := "package main\n\nfunc hello() string { return \"hi\" }\n"
	if string(data) != want {
		t.Fatalf("content = %q, want %q", data, want)
	}
}

func TestEditFile_RejectsAmbiguousFragment(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "a.txt"), "same\nsame\n")

	tool := NewEditFile(root)
	args, _ := json.Marshal(map[string]string{"path": "a.txt", "old_text": "same", "new_text": "other"})
	if _, err := tool.Execute(context.Background(), args); err == nil {
		t.Fatal("ambiguous edit: expected error, got nil")
	}
}

func TestEditFile_RejectsMissingFragment(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "a.txt"), "content")

	tool := NewEditFile(root)
	args, _ := json.Marshal(map[string]string{"path": "a.txt", "old_text": "missing", "new_text": "x"})
	if _, err := tool.Execute(context.Background(), args); err == nil {
		t.Fatal("missing fragment: expected error, got nil")
	}
}

func TestEditFile_RejectsEmptyOldText(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "b.txt"), "content")

	tool := NewEditFile(root)
	args, _ := json.Marshal(map[string]string{"path": "b.txt", "old_text": "", "new_text": "x"})
	if _, err := tool.Execute(context.Background(), args); err == nil {
		t.Fatal("empty old_text: expected error, got nil")
	}
}

func TestEditFile_RejectsBinaryAndBlocked(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "bin.dat"), []byte{0x00, 0x01}, 0o600); err != nil {
		t.Fatalf("write binary: %v", err)
	}
	writeTestFile(t, filepath.Join(root, ".env"), "SECRET=1")

	tool := NewEditFile(root)
	for _, path := range []string{"bin.dat", ".env"} {
		args, _ := json.Marshal(map[string]string{"path": path, "old_text": "a", "new_text": "b"})
		if _, err := tool.Execute(context.Background(), args); err == nil {
			t.Errorf("edit_file(%q): expected error, got nil", path)
		}
	}
}

func TestEditFile_Definition(t *testing.T) {
	tool := NewEditFile(t.TempDir())
	def := tool.Definition()
	if def.Function.Name != "edit_file" {
		t.Fatalf("name = %q", def.Function.Name)
	}
	if _, ok := def.Function.Parameters["properties"]; !ok {
		t.Fatal("parameters are missing properties")
	}
}
