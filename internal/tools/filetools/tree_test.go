package filetools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func mustMkdir(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
}

func TestTree_ShowsNestedStructure(t *testing.T) {
	root := t.TempDir()
	mustMkdir(t, filepath.Join(root, "cmd", "cli"))
	mustMkdir(t, filepath.Join(root, "internal", "agent"))
	writeTestFile(t, filepath.Join(root, "go.mod"), "module x")
	writeTestFile(t, filepath.Join(root, "cmd", "cli", "main.go"), "package main")
	writeTestFile(t, filepath.Join(root, "internal", "agent", "loop.go"), "package agent")

	tool := NewTree(root)
	out, err := tool.Execute(context.Background(), json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}

	for _, want := range []string{"cmd/", "cli/", "main.go", "internal/", "agent/", "loop.go", "go.mod"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
	if !strings.HasPrefix(out, "./\n") {
		t.Errorf("output should start with root marker, got:\n%s", out)
	}
}

func TestTree_DepthLimit(t *testing.T) {
	root := t.TempDir()
	mustMkdir(t, filepath.Join(root, "a", "b", "c"))
	writeTestFile(t, filepath.Join(root, "a", "b", "c", "deep.txt"), "x")

	tool := NewTree(root)
	out, err := tool.Execute(context.Background(), json.RawMessage(`{"depth":1}`))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if strings.Contains(out, "b/") || strings.Contains(out, "deep.txt") {
		t.Errorf("depth=1 should not show nested entries:\n%s", out)
	}
	if !strings.Contains(out, "a/") {
		t.Errorf("depth=1 should show first level:\n%s", out)
	}
}

func TestTree_HidesBlockedAndIgnored(t *testing.T) {
	root := t.TempDir()
	mustMkdir(t, filepath.Join(root, ".git"))
	mustMkdir(t, filepath.Join(root, "node_modules", "pkg"))
	writeTestFile(t, filepath.Join(root, ".env"), "SECRET=1")
	writeTestFile(t, filepath.Join(root, ".git", "config"), "x")
	writeTestFile(t, filepath.Join(root, "node_modules", "pkg", "index.js"), "x")
	writeTestFile(t, filepath.Join(root, "visible.txt"), "x")

	tool := NewTree(root)
	out, err := tool.Execute(context.Background(), json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if strings.Contains(out, ".env") || strings.Contains(out, ".git") || strings.Contains(out, "node_modules") {
		t.Errorf("output should hide blocked and generated entries:\n%s", out)
	}
	if !strings.Contains(out, "visible.txt") {
		t.Errorf("output missing visible.txt:\n%s", out)
	}
}

func TestTree_Subdirectory(t *testing.T) {
	root := t.TempDir()
	mustMkdir(t, filepath.Join(root, "internal"))
	writeTestFile(t, filepath.Join(root, "internal", "a.go"), "x")
	writeTestFile(t, filepath.Join(root, "README.md"), "x")

	tool := NewTree(root)
	out, err := tool.Execute(context.Background(), json.RawMessage(`{"path":"internal"}`))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if !strings.HasPrefix(out, "internal/\n") || strings.Contains(out, "README.md") {
		t.Errorf("unexpected subtree output:\n%s", out)
	}
}

func TestTree_EmptyDirectory(t *testing.T) {
	tool := NewTree(t.TempDir())
	out, err := tool.Execute(context.Background(), json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if out != "(empty directory)" {
		t.Fatalf("output = %q", out)
	}
}

func TestTree_InvalidDepth(t *testing.T) {
	tool := NewTree(t.TempDir())
	for _, raw := range []string{`{"depth":7}`, `{"depth":-1}`} {
		if _, err := tool.Execute(context.Background(), json.RawMessage(raw)); err == nil {
			t.Errorf("Execute(%s): expected error, got nil", raw)
		}
	}
}

func TestTree_RejectsFileAndTraversal(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "a.txt"), "x")

	tool := NewTree(root)
	for _, raw := range []string{`{"path":"a.txt"}`, `{"path":"../"}`} {
		if _, err := tool.Execute(context.Background(), json.RawMessage(raw)); err == nil {
			t.Errorf("Execute(%s): expected error, got nil", raw)
		}
	}
}

func TestTree_InvalidArguments(t *testing.T) {
	tool := NewTree(t.TempDir())
	if _, err := tool.Execute(context.Background(), json.RawMessage(`not-json`)); err == nil {
		t.Fatal("tree with invalid arguments: expected error, got nil")
	}
}

func TestTree_Definition(t *testing.T) {
	tool := NewTree(t.TempDir())
	def := tool.Definition()
	if def.Function.Name != "tree" {
		t.Fatalf("name = %q", def.Function.Name)
	}
	if _, ok := def.Function.Parameters["properties"]; !ok {
		t.Fatal("parameters are missing properties")
	}
}
