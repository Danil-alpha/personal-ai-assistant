package agent

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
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
	for _, want := range []string{"project rules", "summary", "## Доступные скиллы", "- deploy - Deploy the service to staging.", "load_skill"} {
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
	got := AppendSkills("prompt", "- a - Does a.")
	if !strings.HasPrefix(got, "prompt\n\n## Доступные скиллы\n") || !strings.HasSuffix(got, "\n- a - Does a.") {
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

func TestExecuteToolCallSanitizesInvalidUTF8(t *testing.T) {
	reg, err := tools.NewRegistry(t.TempDir())
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	reg.Register(stubTool{name: "raw", out: "вывод \xff\xfe не в UTF-8"})

	got := executeToolCall(context.Background(), reg, gateway.ToolCall{
		Function: gateway.FunctionCall{Name: "raw", Arguments: `{}`},
	})
	if want := "вывод \uFFFD не в UTF-8"; got != want {
		t.Fatalf("tool output = %q, want %q", got, want)
	}
}

// checkToolCallPairs проверяет, что за каждым сообщением ассистента с tool_calls идут
// tool-сообщения ровно с id его вызовов, а других tool-сообщений нет.
func checkToolCallPairs(t *testing.T, messages []gateway.Message) {
	t.Helper()
	for i := 0; i < len(messages); i++ {
		msg := messages[i]
		switch {
		case msg.Role == "tool":
			t.Fatalf("message %d is a tool result without a preceding tool call: %+v", i, msg)
		case msg.Role == "assistant" && len(msg.ToolCalls) > 0:
			want := make(map[string]bool, len(msg.ToolCalls))
			for _, call := range msg.ToolCalls {
				want[call.ID] = true
			}
			for range msg.ToolCalls {
				i++
				if i >= len(messages) || messages[i].Role != "tool" || !want[messages[i].ToolCallID] {
					t.Fatalf("tool call group is not followed by a result for each call: %+v", messages)
				}
				delete(want, messages[i].ToolCallID)
			}
		}
	}
}

func TestBuildGatewayMessagesRepairsDanglingToolCalls(t *testing.T) {
	rawCalls := json.RawMessage(`[{"id":"call_1","type":"function","function":{"name":"run_command","arguments":"{}"}},{"id":"call_2","type":"function","function":{"name":"get_current_time","arguments":"{}"}}]`)
	msgs, err := buildGatewayMessages("sys", []store.Message{
		{ID: 1, Role: "user", Content: "запусти команду"},
		{ID: 2, Role: "assistant", Content: "Проверяю.", ToolCalls: rawCalls},
		// call_1 остался без ответа: ход оборвался. call_unknown - ответ на вызов, которого не было.
		{ID: 3, Role: "tool", ToolCallID: "call_2", Content: `{"now":"2026-12-06T13:28:00Z"}`},
		{ID: 4, Role: "tool", ToolCallID: "call_unknown", Content: `{"stray":true}`},
		{ID: 5, Role: "user", Content: "qwe"},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// system, user, assistant, tool(call_2), tool(call_1), user
	if len(msgs) != 6 || msgs[5].Role != "user" {
		t.Fatalf("repaired messages = %+v, want 6 ending with the new user message", msgs)
	}
	checkToolCallPairs(t, msgs)
	if msgs[3].ToolCallID != "call_2" || msgs[4].ToolCallID != "call_1" || msgs[4].Content != missingToolResult {
		t.Fatalf("repaired tool results = %+v", msgs[3:5])
	}
}

// guardedStubTool - stubTool, вызов которого требует подтверждения пользователя.
type guardedStubTool struct{ stubTool }

func (guardedStubTool) RequiresApproval() bool { return true }

// newToolCallGateway отвечает на первый запрос хода вызовом call, на остальные - финальным
// ответом. Возвращает запросы хода по порядку.
func newToolCallGateway(t *testing.T, call gateway.ToolCall) (*gateway.Client, func() []gateway.ChatRequest) {
	t.Helper()

	var mu sync.Mutex
	var chats []gateway.ChatRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req gateway.ChatRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode chat request: %v", err)
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}

		mu.Lock()
		chats = append(chats, req)
		message := gateway.Message{Role: "assistant", Content: "done"}
		if len(chats) == 1 {
			message.ToolCalls = []gateway.ToolCall{call}
		}
		mu.Unlock()

		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{"message": message, "finish_reason": "stop"}},
		})
	}))
	t.Cleanup(server.Close)

	return gateway.NewClient(server.URL, "test-key"), func() []gateway.ChatRequest {
		mu.Lock()
		defer mu.Unlock()
		return append([]gateway.ChatRequest(nil), chats...)
	}
}

// Ход оборвался после того, как сообщение ассистента с tool_calls уже сохранено (здесь - ошибка
// подтверждения). Следующий ход должен пройти: вызов без результата закрывается синтетическим
// ответом, а не уходит шлюзу как есть.
func TestRunTurn_RecoversAfterInterruptedToolTurn(t *testing.T) {
	st, userID := newTestStore(t)
	ctx := context.Background()
	sess, err := st.CreateSession(ctx, userID, "cli")
	if err != nil {
		t.Fatalf("create session: %v", err)
	}

	registry, err := tools.NewRegistry(t.TempDir())
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	registry.Register(guardedStubTool{stubTool{name: "run_command", out: `{"ok":true}`}})

	call := gateway.ToolCall{
		ID:       "call_interrupted",
		Type:     "function",
		Function: gateway.FunctionCall{Name: "run_command", Arguments: `{"command":"Write-Output 'строка'"}`},
	}
	gw, chats := newToolCallGateway(t, call)
	runner := NewRunner(Config{Model: "test", Approver: ApproveFunc(
		func(context.Context, ApprovalRequest) (bool, error) {
			return false, errors.New("stdin closed")
		},
	)}, st, gw, registry, nil, nil)

	if _, err := runner.RunTurn(ctx, sess.ID, "запусти команду"); err == nil {
		t.Fatal("RunTurn with failed approval: expected error, got nil")
	}

	res, err := runner.RunTurn(ctx, sess.ID, "дальше")
	if err != nil {
		t.Fatalf("RunTurn after interrupted turn: %v", err)
	}
	if res.Reply != "done" {
		t.Fatalf("reply = %q, want done", res.Reply)
	}

	sent := chats()[1].Messages
	checkToolCallPairs(t, sent)
	if !strings.Contains(sent[len(sent)-2].Content, `"error"`) || sent[len(sent)-2].ToolCallID != call.ID {
		t.Fatalf("dangling call was not closed with an error result: %+v", sent)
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
