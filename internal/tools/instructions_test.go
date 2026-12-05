package tools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadInstructions_BothFiles(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "AGENTS.md"), []byte("Project guidance"), 0o600); err != nil {
		t.Fatalf("write AGENTS.md: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "SKILL.md"), []byte("Skill guidance"), 0o600); err != nil {
		t.Fatalf("write SKILL.md: %v", err)
	}

	reg, err := NewRegistry(root)
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	got, err := reg.LoadInstructions()
	if err != nil {
		t.Fatalf("LoadInstructions: %v", err)
	}

	want := "# AGENTS.md\nProject guidance\n\n# SKILL.md\nSkill guidance"
	if got != want {
		t.Fatalf("LoadInstructions() = %q, want %q", got, want)
	}
}

func TestLoadInstructions_OneFile(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "SKILL.md"), []byte("Only skill"), 0o600); err != nil {
		t.Fatalf("write SKILL.md: %v", err)
	}

	reg, err := NewRegistry(root)
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	got, err := reg.LoadInstructions()
	if err != nil {
		t.Fatalf("LoadInstructions: %v", err)
	}
	if got != "# SKILL.md\nOnly skill" {
		t.Fatalf("LoadInstructions() = %q", got)
	}
}

func TestLoadInstructions_NoFiles(t *testing.T) {
	reg, err := NewRegistry(t.TempDir())
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	got, err := reg.LoadInstructions()
	if err != nil {
		t.Fatalf("LoadInstructions: %v", err)
	}
	if got != "" {
		t.Fatalf("LoadInstructions() = %q, want empty string", got)
	}
}

func TestLoadInstructions_RejectsOversizedFile(t *testing.T) {
	root := t.TempDir()
	content := strings.Repeat("x", 256*1024+1)
	if err := os.WriteFile(filepath.Join(root, "AGENTS.md"), []byte(content), 0o600); err != nil {
		t.Fatalf("write AGENTS.md: %v", err)
	}

	reg, err := NewRegistry(root)
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	if _, err := reg.LoadInstructions(); err == nil {
		t.Fatal("LoadInstructions with oversized file: expected error, got nil")
	}
}

func TestLoadInstructions_RejectsBinaryFile(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "SKILL.md"), []byte{'x', 0, 'y'}, 0o600); err != nil {
		t.Fatalf("write SKILL.md: %v", err)
	}

	reg, err := NewRegistry(root)
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	if _, err := reg.LoadInstructions(); err == nil {
		t.Fatal("LoadInstructions with binary file: expected error, got nil")
	}
}

func TestLoadInstructionsFor_CombinesHierarchy(t *testing.T) {
	root := t.TempDir()
	writeInstructions(t, root, "AGENTS.md", "root rules")
	writeInstructions(t, root, "internal/AGENTS.md", "internal rules")
	writeInstructions(t, root, "internal/agent/AGENTS.md", "agent rules")
	writeInstructions(t, root, "internal/agent/SKILL.md", "agent skill")

	reg, err := NewRegistry(root)
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}

	got, err := reg.LoadInstructionsFor("internal/agent/loop.go")
	if err != nil {
		t.Fatalf("LoadInstructionsFor: %v", err)
	}

	want := "# AGENTS.md\nroot rules\n\n" +
		"# internal/AGENTS.md\ninternal rules\n\n" +
		"# internal/agent/AGENTS.md\nagent rules\n\n" +
		"# internal/agent/SKILL.md\nagent skill"
	if got != want {
		t.Fatalf("LoadInstructionsFor() = %q, want %q", got, want)
	}
}

func TestLoadInstructionsFor_NestedOnly(t *testing.T) {
	root := t.TempDir()
	writeInstructions(t, root, "internal/AGENTS.md", "internal rules")

	reg, err := NewRegistry(root)
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}

	got, err := reg.LoadInstructionsFor("internal/agent/loop.go")
	if err != nil {
		t.Fatalf("LoadInstructionsFor: %v", err)
	}
	if got != "# internal/AGENTS.md\ninternal rules" {
		t.Fatalf("LoadInstructionsFor() = %q", got)
	}
}

func TestLoadInstructionsFor_Directory(t *testing.T) {
	root := t.TempDir()
	writeInstructions(t, root, "AGENTS.md", "root rules")
	writeInstructions(t, root, "cmd/AGENTS.md", "cmd rules")

	reg, err := NewRegistry(root)
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}

	got, err := reg.LoadInstructionsFor("cmd")
	if err != nil {
		t.Fatalf("LoadInstructionsFor: %v", err)
	}
	if !strings.Contains(got, "root rules") || !strings.Contains(got, "cmd rules") {
		t.Fatalf("LoadInstructionsFor() = %q", got)
	}
}

func TestLoadInstructionsFor_RejectsBlockedPath(t *testing.T) {
	reg, err := NewRegistry(t.TempDir())
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	if _, err := reg.LoadInstructionsFor(".git"); err == nil {
		t.Fatal("LoadInstructionsFor on blocked path: expected error, got nil")
	}
}

func TestLoadInstructions_NoDuplicateHeaderWhenFileHasH1(t *testing.T) {
	root := t.TempDir()
	writeInstructions(t, root, "AGENTS.md", "# AGENTS.md\n\n## Rules\nDo this.")

	reg, err := NewRegistry(root)
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	got, err := reg.LoadInstructions()
	if err != nil {
		t.Fatalf("LoadInstructions: %v", err)
	}
	if strings.Count(got, "# AGENTS.md") != 1 {
		t.Fatalf("header duplicated: %q", got)
	}
	if !strings.HasPrefix(got, "<!-- AGENTS.md -->\n# AGENTS.md") {
		t.Fatalf("unexpected prefix: %q", got)
	}
}

func writeInstructions(t *testing.T, root, rel, content string) {
	t.Helper()
	abs := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		t.Fatalf("mkdir for %s: %v", rel, err)
	}
	if err := os.WriteFile(abs, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", rel, err)
	}
}
