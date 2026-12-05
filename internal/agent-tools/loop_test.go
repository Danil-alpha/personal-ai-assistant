package agent

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"personal-ai-assistant/internal/gateway"
	"personal-ai-assistant/internal/store"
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
func (s stubTool) Execute(_ context.Context, _ string) (string, error) {
	return s.out, s.err
}

func TestRegistryDefinitionsAndExecution(t *testing.T) {
	reg := NewRegistry(
		stubTool{name: "echo", out: `{"ok":true}`},
		stubTool{name: "echo", out: "duplicate-ignored"},
		nil,
	)

	defs := reg.Definitions()
	if len(defs) != 1 {
		t.Fatalf("expected 1 unique tool definition, got %d", len(defs))
	}
	if defs[0].Function.Name != "echo" {
		t.Fatalf("expected tool name echo, got %q", defs[0].Function.Name)
	}

	got := executeToolCall(context.Background(), reg, "echo", `{}`)
	if got != `{"ok":true}` {
		t.Fatalf("unexpected tool output: %q", got)
	}

	unknownOut := executeToolCall(context.Background(), reg, "missing_tool", `{}`)
	if !strings.Contains(unknownOut, "unknown tool: missing_tool") {
		t.Fatalf("expected unknown tool error payload, got %q", unknownOut)
	}
}

func TestBuildSystemPrompt(t *testing.T) {
	prompt := BuildSystemPrompt("Base prompt", "Rule 1", "Summary text")
	if !strings.Contains(prompt, "Base prompt") ||
		!strings.Contains(prompt, "Rule 1") ||
		!strings.Contains(prompt, "Summary text") {
		t.Fatalf("expected all sections in system prompt, got:\n%s", prompt)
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

func (panicTool) Execute(_ context.Context, _ string) (string, error) {
	panic("unexpected failure")
}

func TestExecuteToolCallGuardrails(t *testing.T) {
	reg := NewRegistry(panicTool{})

	badJSON := executeToolCall(context.Background(), reg, "boom", `{invalid`)
	if !strings.Contains(badJSON, "invalid JSON arguments") {
		t.Fatalf("expected invalid JSON error, got %q", badJSON)
	}

	panicked := executeToolCall(context.Background(), reg, "boom", `{}`)
	if !strings.Contains(panicked, "tool panic: unexpected failure") {
		t.Fatalf("expected recovered panic message, got %q", panicked)
	}
}
