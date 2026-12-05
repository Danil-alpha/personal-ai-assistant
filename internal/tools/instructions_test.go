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
