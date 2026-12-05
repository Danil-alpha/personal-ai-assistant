package filetools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSearchFiles_RespectsGitIgnore(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "ignored-dir"), 0o755); err != nil {
		t.Fatalf("mkdir ignored-dir: %v", err)
	}
	writeTestFile(t, filepath.Join(root, ".gitignore"), "*.log\nignored-dir/\n!keep.log\n")
	writeTestFile(t, filepath.Join(root, "ignored.log"), "needle ignored")
	writeTestFile(t, filepath.Join(root, "keep.log"), "needle included")
	writeTestFile(t, filepath.Join(root, "visible.txt"), "needle visible")
	writeTestFile(t, filepath.Join(root, "ignored-dir", "inside.txt"), "needle hidden")

	tool := NewSearchFiles(root)
	out, err := tool.Execute(context.Background(), json.RawMessage(`{"query":"needle"}`))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if !strings.Contains(out, "keep.log:1:") || !strings.Contains(out, "visible.txt:1:") {
		t.Fatalf("expected non-ignored and negated files: %q", out)
	}
	for _, unexpected := range []string{"ignored.log", "ignored-dir", "needle hidden"} {
		if strings.Contains(out, unexpected) {
			t.Errorf("output includes ignored path/content %q: %q", unexpected, out)
		}
	}
}

func TestSearchFiles_RespectsNestedGitIgnore(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatalf("mkdir sub: %v", err)
	}
	writeTestFile(t, filepath.Join(root, "sub", ".gitignore"), "*.txt\n!keep.txt\n")
	writeTestFile(t, filepath.Join(root, "sub", "hidden.txt"), "needle hidden")
	writeTestFile(t, filepath.Join(root, "sub", "keep.txt"), "needle visible")

	tool := NewSearchFiles(root)
	out, err := tool.Execute(context.Background(), json.RawMessage(`{"query":"needle"}`))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if !strings.Contains(out, "sub/keep.txt:1:") || strings.Contains(out, "hidden.txt") {
		t.Fatalf("unexpected nested ignore results: %q", out)
	}
}

func TestSearchFiles_SkipsGeneratedDirectories(t *testing.T) {
	root := t.TempDir()
	for _, dir := range []string{"node_modules", "vendor", "dist", "build", "target", ".next", ".cache"} {
		path := filepath.Join(root, dir)
		if err := os.Mkdir(path, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
		writeTestFile(t, filepath.Join(path, "generated.txt"), "needle generated")
	}
	writeTestFile(t, filepath.Join(root, "source.txt"), "needle source")

	tool := NewSearchFiles(root)
	out, err := tool.Execute(context.Background(), json.RawMessage(`{"query":"needle"}`))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if !strings.Contains(out, "source.txt:1:") {
		t.Fatalf("output missing source match: %q", out)
	}
	if strings.Contains(out, "generated.txt") || strings.Contains(out, "needle generated") {
		t.Fatalf("output contains generated directory matches: %q", out)
	}
}

func TestSearchFiles_ExplicitPathSearchesIgnoredDirectory(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "ignored"), 0o755); err != nil {
		t.Fatalf("mkdir ignored: %v", err)
	}
	writeTestFile(t, filepath.Join(root, ".gitignore"), "ignored/\n")
	writeTestFile(t, filepath.Join(root, "ignored", "a.txt"), "needle")

	tool := NewSearchFiles(root)
	out, err := tool.Execute(context.Background(), json.RawMessage(`{"query":"needle","path":"ignored"}`))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if out != "ignored/a.txt:1: needle" {
		t.Fatalf("output = %q, want explicit ignored path match", out)
	}
}

func TestSearchFiles_ExplicitPathSearchesGeneratedDirectory(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "node_modules"), 0o755); err != nil {
		t.Fatalf("mkdir node_modules: %v", err)
	}
	writeTestFile(t, filepath.Join(root, "node_modules", "package.js"), "needle")

	tool := NewSearchFiles(root)
	out, err := tool.Execute(context.Background(), json.RawMessage(`{"query":"needle","path":"node_modules"}`))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if out != "node_modules/package.js:1: needle" {
		t.Fatalf("output = %q, want explicit generated path match", out)
	}
}

func TestSearchFiles_IncludeIgnoredSearchesIgnoredAndGeneratedPaths(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "node_modules"), 0o755); err != nil {
		t.Fatalf("mkdir node_modules: %v", err)
	}
	writeTestFile(t, filepath.Join(root, ".gitignore"), "ignored.txt\n")
	writeTestFile(t, filepath.Join(root, "ignored.txt"), "needle ignored")
	writeTestFile(t, filepath.Join(root, "node_modules", "package.js"), "needle generated")

	tool := NewSearchFiles(root)
	out, err := tool.Execute(context.Background(), json.RawMessage(`{"query":"needle","include_ignored":true}`))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if !strings.Contains(out, "ignored.txt:1:") || !strings.Contains(out, "node_modules/package.js:1:") {
		t.Fatalf("include_ignored should include ignored and generated paths: %q", out)
	}
}

func TestSearchFiles_ExplicitPathStillHonorsNestedIgnore(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "ignored"), 0o755); err != nil {
		t.Fatalf("mkdir ignored: %v", err)
	}
	writeTestFile(t, filepath.Join(root, ".gitignore"), "ignored/\n")
	writeTestFile(t, filepath.Join(root, "ignored", ".gitignore"), "nested.txt\n")
	writeTestFile(t, filepath.Join(root, "ignored", "visible.txt"), "needle visible")
	writeTestFile(t, filepath.Join(root, "ignored", "nested.txt"), "needle hidden")

	tool := NewSearchFiles(root)
	out, err := tool.Execute(context.Background(), json.RawMessage(`{"query":"needle","path":"ignored"}`))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if !strings.Contains(out, "visible.txt:1:") || strings.Contains(out, "nested.txt") {
		t.Fatalf("explicit path should retain its local ignore rules: %q", out)
	}
}
