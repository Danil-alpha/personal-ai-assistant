package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"personal-ai-assistant/internal/gateway"
	"personal-ai-assistant/internal/store"
	"personal-ai-assistant/internal/tools"
)

type stubTool struct {
	name string
	out  string
	err  error
}

func (s stubTool) Name() string { return s.name }
func (s stubTool) Definition() gateway.ToolDefinition {
	return gateway.ToolDefinition{
		Type: "function",
		Function: gateway.FunctionDefinition{
			Name:        s.name,
			Description: "stub",
			Parameters:  map[string]any{"type": "object"},
		},
	}
}
func (s stubTool) Execute(_ context.Context, _ json.RawMessage) (string, error) {
	return s.out, s.err
}

func TestExecuteToolCall(t *testing.T) {
	reg, err := tools.NewRegistry(t.TempDir())
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	reg.Register(stubTool{name: "echo", out: `{"ok":true}`})

	got := executeToolCall(context.Background(), reg, gateway.ToolCall{
		Function: gateway.FunctionCall{Name: "echo", Arguments: `{}`},
	})
	if got != `{"ok":true}` {
		t.Fatalf("unexpected tool output: %q", got)
	}

	unknownOut := executeToolCall(context.Background(), reg, gateway.ToolCall{
		Function: gateway.FunctionCall{Name: "missing_tool", Arguments: `{}`},
	})
	if !strings.Contains(unknownOut, "unknown tool") {
		t.Fatalf("expected unknown tool error payload, got %q", unknownOut)
	}
}

func TestLoadInstructionsUsesWorkspaceRegistry(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "AGENTS.md"), []byte("project rules"), 0o600); err != nil {
		t.Fatalf("write AGENTS.md: %v", err)
	}
	skillDir := filepath.Join(root, "skills", "deploy")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatalf("mkdir skills/deploy: %v", err)
	}
	skill := "---\nname: deploy\ndescription: Deploy the service to staging.\n---\nRun deploy.sh.\n"
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte(skill), 0o600); err != nil {
		t.Fatalf("write SKILL.md: %v", err)
	}

	registry, err := tools.NewRegistry(root)
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	instructions, err := registry.LoadInstructions()
	if err != nil {
		t.Fatalf("LoadInstructions: %v", err)
	}
	prompt := AppendSkills(AppendSummary(BuildSystemPrompt("base", instructions), "summary"), registry.SkillsPrompt())
	for _, want := range []string{"project rules", "summary", "## Доступные скиллы", "- deploy — Deploy the service to staging.", "load_skill"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("system prompt %q missing %q", prompt, want)
		}
	}
	if strings.Contains(prompt, "Run deploy.sh") {
		t.Errorf("skill body must not be loaded into the prompt eagerly: %q", prompt)
	}
}

func TestAppendSkills(t *testing.T) {
	if got := AppendSkills("prompt", "  "); got != "prompt" {
		t.Fatalf("AppendSkills with blank list = %q, want unchanged prompt", got)
	}
	got := AppendSkills("prompt", "- a — Does a.")
	if !strings.HasPrefix(got, "prompt\n\n## Доступные скиллы\n") || !strings.HasSuffix(got, "\n- a — Does a.") {
		t.Fatalf("AppendSkills = %q", got)
	}
}

func TestBuildSystemPrompt(t *testing.T) {
	prompt := AppendSummary(BuildSystemPrompt("Base prompt", "Rule 1"), "Summary text")
	if !strings.Contains(prompt, "Base prompt") ||
		!strings.Contains(prompt, "Rule 1") ||
		!strings.Contains(prompt, "Summary text") {
		t.Fatalf("expected all sections in system prompt, got:\n%s", prompt)
	}
	if want := "Base prompt\n\n## Инструкции проекта\nRule 1\n\n## Контекст предыдущих сообщений\nSummary text"; prompt != want {
		t.Fatalf("system prompt layout =\n%s\nwant:\n%s", prompt, want)
	}
}

func TestAppendSummary(t *testing.T) {
	if got := AppendSummary("prompt", "  "); got != "prompt" {
		t.Fatalf("AppendSummary with blank summary = %q, want unchanged prompt", got)
	}
	if got, want := AppendSummary("prompt", " summary "), "prompt\n\n## Контекст предыдущих сообщений\nsummary"; got != want {
		t.Fatalf("AppendSummary = %q, want %q", got, want)
	}
}

func TestBuildGatewayMessagesRestoresToolCalls(t *testing.T) {
	rawCalls := json.RawMessage(`[{"id":"call_1","type":"function","function":{"name":"get_current_time","arguments":"{}"}}]`)
	msgs, err := buildGatewayMessages("sys", []store.Message{
		{ID: 1, Role: "user", Content: "hi"},
		{ID: 2, Role: "assistant", ToolCalls: rawCalls},
		{ID: 3, Role: "tool", ToolCallID: "call_1", Content: `{"now":"2026-12-05T14:45:00Z"}`},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(msgs) != 4 {
		t.Fatalf("expected 4 messages, got %d", len(msgs))
	}
	if len(msgs[2].ToolCalls) != 1 || msgs[2].ToolCalls[0].ID != "call_1" {
		t.Fatalf("expected tool call call_1 to be restored, got %+v", msgs[2].ToolCalls)
	}
	if msgs[3].ToolCallID != "call_1" || msgs[3].Role != "tool" {
		t.Fatalf("expected tool message with call_1, got %+v", msgs[3])
	}
}

type panicTool struct{}

func (panicTool) Name() string { return "boom" }
func (panicTool) Definition() gateway.ToolDefinition {
	return gateway.ToolDefinition{
		Type: "function",
		Function: gateway.FunctionDefinition{
			Name:        "boom",
			Description: "panics for testing",
			Parameters:  map[string]any{"type": "object"},
		},
	}
}

func (panicTool) Execute(_ context.Context, _ json.RawMessage) (string, error) {
	panic("unexpected failure")
}

func TestExecuteToolCallGuardrails(t *testing.T) {
	reg, err := tools.NewRegistry(t.TempDir())
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	reg.Register(panicTool{})

	badJSON := executeToolCall(context.Background(), reg, gateway.ToolCall{
		Function: gateway.FunctionCall{Name: "boom", Arguments: `{invalid`},
	})
	if !strings.Contains(badJSON, "invalid JSON arguments") {
		t.Fatalf("expected invalid JSON error, got %q", badJSON)
	}

	panicked := executeToolCall(context.Background(), reg, gateway.ToolCall{
		Function: gateway.FunctionCall{Name: "boom", Arguments: `{}`},
	})
	if !strings.Contains(panicked, "tool panic: unexpected failure") {
		t.Fatalf("expected recovered panic message, got %q", panicked)
	}
}
