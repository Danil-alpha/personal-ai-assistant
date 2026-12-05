package tools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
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

	want := []string{"get_current_time", "list_dir", "read_file", "search_files"}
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

	want := []string{"alpha", "get_current_time", "list_dir", "read_file", "search_files", "zeta"}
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
