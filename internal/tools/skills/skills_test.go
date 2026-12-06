package skills

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeSkill(t *testing.T, root, dir, content string) {
	t.Helper()
	abs := filepath.Join(root, "skills", dir, "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
	if err := os.WriteFile(abs, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", dir, err)
	}
}

const sampleSkill = `---
name: pdf-processing
description: Extract PDF text, fill forms, merge files. Use when handling PDFs.
license: Apache-2.0
compatibility: Requires Python 3.14+ and uv
metadata:
  author: example-org
  version: "1.0"
allowed-tools: Bash(pdftotext:*) Read
---
# PDF processing

## Steps

1. Extract text with pdftotext.
2. See references/FORMS.md for form templates.
`

func TestParse_FullFrontmatter(t *testing.T) {
	skill, err := Parse(sampleSkill)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if skill.Name != "pdf-processing" || skill.Description == "" {
		t.Fatalf("unexpected skill: %+v", skill)
	}
	if skill.License != "Apache-2.0" || skill.Compatibility != "Requires Python 3.14+ and uv" {
		t.Fatalf("optional fields not parsed: %+v", skill)
	}
	if skill.AllowedTools != "Bash(pdftotext:*) Read" {
		t.Fatalf("allowed-tools = %q", skill.AllowedTools)
	}
	if skill.Metadata["author"] != "example-org" || skill.Metadata["version"] != "1.0" {
		t.Fatalf("metadata = %v", skill.Metadata)
	}
	if want := "# PDF processing"; !strings.HasPrefix(skill.Body, want) {
		t.Fatalf("body = %q, want prefix %q", skill.Body, want)
	}
	if !strings.Contains(skill.Body, "references/FORMS.md") {
		t.Fatalf("body lost references: %q", skill.Body)
	}
}

func TestParse_MinimalFrontmatter(t *testing.T) {
	skill, err := Parse("---\nname: data-analysis\ndescription: Analyse data.\n---\nDo analysis.\n")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if skill.Name != "data-analysis" || skill.Description != "Analyse data." || skill.Body != "Do analysis." {
		t.Fatalf("unexpected skill: %+v", skill)
	}
	if skill.Metadata != nil {
		t.Fatalf("metadata must be nil when absent, got %v", skill.Metadata)
	}
}

func TestParse_EmptyBody(t *testing.T) {
	skill, err := Parse("---\r\nname: empty-body\r\ndescription: No instructions.\r\n---\r\n")
	if err != nil {
		t.Fatalf("Parse with CRLF: %v", err)
	}
	if skill.Body != "" {
		t.Fatalf("body = %q, want empty", skill.Body)
	}
}

func TestParse_Errors(t *testing.T) {
	tests := map[string]string{
		"missing frontmatter":      "# Just markdown\n",
		"unterminated frontmatter": "---\nname: x\n",
		"missing name":             "---\ndescription: Something.\n---\n",
		"missing description":      "---\nname: something\n---\n",
		"uppercase name":           "---\nname: PDF-Processing\ndescription: d.\n---\n",
		"leading hyphen":           "---\nname: -pdf\ndescription: d.\n---\n",
		"trailing hyphen":          "---\nname: pdf-\ndescription: d.\n---\n",
		"consecutive hyphens":      "---\nname: pdf--processing\ndescription: d.\n---\n",
		"underscore in name":       "---\nname: pdf_processing\ndescription: d.\n---\n",
		"name too long":            "---\nname: " + strings.Repeat("a", maxNameLen+1) + "\ndescription: d.\n---\n",
		"description too long":     "---\nname: long-desc\ndescription: " + strings.Repeat("x", maxDescriptionLen+1) + "\n---\n",
		"compatibility too long":   "---\nname: compat\ndescription: d.\ncompatibility: " + strings.Repeat("x", maxCompatLen+1) + "\n---\n",
		"invalid yaml":             "---\nname: [broken\ndescription: d.\n---\n",
		"frontmatter is not a map": "---\njust text\n---\n",
	}

	for name, content := range tests {
		if _, err := Parse(content); err == nil {
			t.Errorf("Parse(%s): expected error, got nil", name)
		}
	}
}

func TestLoad_FindsSkillsSorted(t *testing.T) {
	root := t.TempDir()
	writeSkill(t, root, "zeta", "---\nname: zeta\ndescription: Last.\n---\n")
	writeSkill(t, root, "alpha", "---\nname: alpha\ndescription: First.\n---\n")

	catalog, err := Load(root)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got := catalog.Names(); strings.Join(got, ",") != "alpha,zeta" {
		t.Fatalf("Names() = %v, want [alpha zeta]", got)
	}
	skill, ok := catalog.Get("alpha")
	if !ok || skill.Dir != "skills/alpha" {
		t.Fatalf("Get(alpha) = %+v, %v", skill, ok)
	}
	if want := "- alpha — First.\n- zeta — Last."; catalog.Prompt() != want {
		t.Fatalf("Prompt() = %q, want %q", catalog.Prompt(), want)
	}
}

func TestLoad_WithoutSkillsDir(t *testing.T) {
	catalog, err := Load(t.TempDir())
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(catalog.List()) != 0 || catalog.Prompt() != "" {
		t.Fatalf("expected empty catalog, got %+v", catalog.List())
	}
	if _, ok := catalog.Get("anything"); ok {
		t.Fatal("Get on empty catalog must fail")
	}
}

func TestLoad_IgnoresEntriesWithoutSkillFile(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "skills", "empty-dir"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "skills", "README.md"), []byte("not a skill"), 0o600); err != nil {
		t.Fatalf("write README: %v", err)
	}
	writeSkill(t, root, "real", "---\nname: real\ndescription: Real skill.\n---\n")

	catalog, err := Load(root)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got := catalog.Names(); len(got) != 1 || got[0] != "real" {
		t.Fatalf("Names() = %v, want [real]", got)
	}
}

func TestLoad_NameMustMatchDirectory(t *testing.T) {
	root := t.TempDir()
	writeSkill(t, root, "wrong-dir", "---\nname: other-name\ndescription: d.\n---\n")

	if _, err := Load(root); err == nil {
		t.Fatal("Load with mismatched name: expected error, got nil")
	}
}

func TestLoad_InvalidSkillFails(t *testing.T) {
	root := t.TempDir()
	writeSkill(t, root, "broken", "# no frontmatter\n")

	if _, err := Load(root); err == nil {
		t.Fatal("Load with invalid SKILL.md: expected error, got nil")
	}
}

func TestLoad_RejectsBinaryAndOversized(t *testing.T) {
	root := t.TempDir()
	bin := filepath.Join(root, "skills", "binary", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(bin, []byte{'-', '-', '-', '\n', 'n', 0}, 0o600); err != nil {
		t.Fatalf("write binary: %v", err)
	}
	if _, err := Load(root); err == nil {
		t.Fatal("Load with binary SKILL.md: expected error, got nil")
	}

	root = t.TempDir()
	writeSkill(t, root, "big", "---\nname: big\ndescription: "+strings.Repeat("x", 256*1024)+"\n---\n")
	if _, err := Load(root); err == nil {
		t.Fatal("Load with oversized SKILL.md: expected error, got nil")
	}
}
