package tools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"personal-ai-assistant/internal/gateway"
)

type fakeTool struct {
	name string
}

func (f fakeTool) Name() string {
	return f.name
}

func (f fakeTool) Definition() gateway.ToolDefinition {
	return gateway.ToolDefinition{
		Type:     "function",
		Function: gateway.FunctionDefinition{Name: f.name},
	}
}

func (f fakeTool) Execute(ctx context.Context, args json.RawMessage) (string, error) {
	return f.name + ":" + string(args), nil
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestRegistry_DefaultTools(t *testing.T) {
	reg, err := NewRegistry(t.TempDir())
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}

	defs := reg.Definitions()
	names := make([]string, len(defs))
	for i, def := range defs {
		names[i] = def.Function.Name
	}

	want := []string{"edit_file", "get_current_time", "list_dir", "load_instructions", "load_skill", "read_file", "search_files", "tree", "write_file"}
	if !reflect.DeepEqual(names, want) {
		t.Fatalf("default tools = %v, want %v", names, want)
	}
}

func TestRegistry_DefinitionsAreSorted(t *testing.T) {
	reg, err := NewRegistry(t.TempDir())
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	reg.Register(fakeTool{name: "zeta"})
	reg.Register(fakeTool{name: "alpha"})

	defs := reg.Definitions()
	names := make([]string, len(defs))
	for i, def := range defs {
		names[i] = def.Function.Name
	}

	want := []string{"alpha", "edit_file", "get_current_time", "list_dir", "load_instructions", "load_skill", "read_file", "search_files", "tree", "write_file", "zeta"}
	if !reflect.DeepEqual(names, want) {
		t.Fatalf("names = %v, want %v", names, want)
	}
}

func TestRegistry_ExecuteUnknownTool(t *testing.T) {
	reg, err := NewRegistry(t.TempDir())
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}

	if _, err := reg.Execute(context.Background(), "missing", nil); err == nil {
		t.Fatal("Execute unknown tool: expected error, got nil")
	}
}

func TestRegistry_ExecuteCall(t *testing.T) {
	reg, err := NewRegistry(t.TempDir())
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	reg.Register(fakeTool{name: "echo"})

	out, err := reg.ExecuteCall(context.Background(), gateway.ToolCall{
		Function: gateway.FunctionCall{Name: "echo", Arguments: `{"q":1}`},
	})
	if err != nil {
		t.Fatalf("ExecuteCall: %v", err)
	}
	if out != `echo:{"q":1}` {
		t.Fatalf("out = %q, want %q", out, `echo:{"q":1}`)
	}
}

func TestRegistry_ExecuteReadFile(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "a.txt"), "hello")

	reg, err := NewRegistry(root)
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}

	out, err := reg.Execute(context.Background(), "read_file", json.RawMessage(`{"path":"a.txt"}`))
	if err != nil {
		t.Fatalf("Execute read_file: %v", err)
	}
	if out != "hello" {
		t.Fatalf("out = %q, want hello", out)
	}
}

func TestRegistry_ExecuteSearchFiles(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "a.txt"), "needle")

	reg, err := NewRegistry(root)
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	out, err := reg.Execute(context.Background(), "search_files", json.RawMessage(`{"query":"needle"}`))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if out != "a.txt:1: needle" {
		t.Fatalf("output = %q", out)
	}
}

func TestRegistry_WriteEditReadRoundTrip(t *testing.T) {
	root := t.TempDir()

	reg, err := NewRegistry(root)
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}

	if _, err := reg.Execute(context.Background(), "write_file", json.RawMessage(`{"path":"notes/a.md","content":"# Title\nold body\n"}`)); err != nil {
		t.Fatalf("write_file: %v", err)
	}
	if _, err := reg.Execute(context.Background(), "edit_file", json.RawMessage(`{"path":"notes/a.md","old_text":"old body","new_text":"new body"}`)); err != nil {
		t.Fatalf("edit_file: %v", err)
	}
	out, err := reg.Execute(context.Background(), "read_file", json.RawMessage(`{"path":"notes/a.md"}`))
	if err != nil {
		t.Fatalf("read_file: %v", err)
	}
	if out != "# Title\nnew body\n" {
		t.Fatalf("read after edit = %q", out)
	}

	tree, err := reg.Execute(context.Background(), "tree", json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("tree: %v", err)
	}
	if !strings.Contains(tree, "notes/") || !strings.Contains(tree, "a.md") {
		t.Fatalf("tree output = %q", tree)
	}
}

func TestRegistry_RequiresApproval(t *testing.T) {
	reg, err := NewRegistry(t.TempDir())
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}

	for name, want := range map[string]bool{
		"write_file":        true,
		"edit_file":         true,
		"read_file":         false,
		"list_dir":          false,
		"tree":              false,
		"search_files":      false,
		"load_instructions": false,
		"load_skill":        false,
		"get_current_time":  false,
		"missing_tool":      false,
	} {
		if got := reg.RequiresApproval(name); got != want {
			t.Errorf("RequiresApproval(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestRegistry_Skills(t *testing.T) {
	root := t.TempDir()
	writeInstructions(t, root, "skills/code-review/SKILL.md", "---\nname: code-review\ndescription: Review Go changes for common mistakes.\n---\nRun go vet and go test. See references/CHECKLIST.md.\n")
	writeInstructions(t, root, "skills/code-review/references/CHECKLIST.md", "# Checklist\n- Check error handling.\n")

	reg, err := NewRegistry(root)
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}

	if want := "- code-review - Review Go changes for common mistakes."; reg.SkillsPrompt() != want {
		t.Fatalf("SkillsPrompt() = %q, want %q", reg.SkillsPrompt(), want)
	}

	out, err := reg.Execute(context.Background(), "load_skill", json.RawMessage(`{"name":"code-review"}`))
	if err != nil {
		t.Fatalf("load_skill: %v", err)
	}
	for _, want := range []string{`Skill "code-review" from skills/code-review`, "Run go vet and go test."} {
		if !strings.Contains(out, want) {
			t.Errorf("load_skill output missing %q:\n%s", want, out)
		}
	}

	// Ресурсы скилла (третий уровень прогрессивной загрузки) читаются обычным read_file.
	ref, err := reg.Execute(context.Background(), "read_file", json.RawMessage(`{"path":"skills/code-review/references/CHECKLIST.md"}`))
	if err != nil {
		t.Fatalf("read_file of skill reference: %v", err)
	}
	if !strings.Contains(ref, "Check error handling") {
		t.Fatalf("read_file of skill reference = %q", ref)
	}

	if _, err := reg.Execute(context.Background(), "load_skill", json.RawMessage(`{"name":"missing"}`)); err == nil {
		t.Fatal("load_skill with unknown name: expected error, got nil")
	}
}

func TestRegistry_WithoutSkills(t *testing.T) {
	reg, err := NewRegistry(t.TempDir())
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	if reg.SkillsPrompt() != "" {
		t.Fatalf("SkillsPrompt() = %q, want empty", reg.SkillsPrompt())
	}
}

func TestRegistry_LoadInstructionsTool(t *testing.T) {
	root := t.TempDir()
	writeInstructions(t, root, "AGENTS.md", "root rules")
	writeInstructions(t, root, "internal/AGENTS.md", "internal rules")

	reg, err := NewRegistry(root)
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	out, err := reg.Execute(context.Background(), "load_instructions", json.RawMessage(`{"path":"internal/agent/loop.go"}`))
	if err != nil {
		t.Fatalf("load_instructions: %v", err)
	}
	if !strings.Contains(out, "root rules") || !strings.Contains(out, "internal rules") {
		t.Fatalf("load_instructions output = %q", out)
	}
	if strings.Index(out, "root rules") > strings.Index(out, "internal rules") {
		t.Fatalf("root instructions must come first: %q", out)
	}
}
