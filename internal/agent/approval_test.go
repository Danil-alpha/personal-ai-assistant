package agent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"personal-ai-assistant/internal/gateway"
	"personal-ai-assistant/internal/tools"
)

type recordingApprover struct {
	calls   []ApprovalRequest
	allowed bool
	err     error
}

func (a *recordingApprover) Approve(_ context.Context, req ApprovalRequest) (bool, error) {
	a.calls = append(a.calls, req)
	return a.allowed, a.err
}

// approvalStubTool — инструмент, который можно пометить как требующий подтверждения.
type approvalStubTool struct {
	name             string
	requiresApproval bool
	executed         int
}

func (s *approvalStubTool) Name() string { return s.name }
func (s *approvalStubTool) Definition() gateway.ToolDefinition {
	return gateway.ToolDefinition{
		Type: "function",
		Function: gateway.FunctionDefinition{
			Name:        s.name,
			Description: "stub",
			Parameters:  map[string]any{"type": "object"},
		},
	}
}
func (s *approvalStubTool) RequiresApproval() bool { return s.requiresApproval }
func (s *approvalStubTool) Execute(_ context.Context, _ json.RawMessage) (string, error) {
	s.executed++
	return "ok", nil
}

func newApprovalRegistry(t *testing.T, tool *approvalStubTool) (*tools.Registry, *tools.Registry) {
	t.Helper()
	reg, err := tools.NewRegistry(t.TempDir())
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	reg.Register(tool)
	return reg, reg
}

func TestAuthorizeToolCall_Denied(t *testing.T) {
	tool := &approvalStubTool{name: "write_file", requiresApproval: true}
	reg, _ := newApprovalRegistry(t, tool)
	approver := &recordingApprover{allowed: false}

	call := gateway.ToolCall{Function: gateway.FunctionCall{Name: "write_file", Arguments: `{"path":"a.txt"}`}}
	denied, err := authorizeToolCall(context.Background(), approver, reg, call)
	if err != nil {
		t.Fatalf("authorizeToolCall: %v", err)
	}
	if !strings.Contains(denied, "denied by user") || !strings.Contains(denied, "write_file") {
		t.Fatalf("deny payload = %q", denied)
	}
	if len(approver.calls) != 1 || approver.calls[0].ToolName != "write_file" {
		t.Fatalf("approver calls = %+v", approver.calls)
	}
	if string(approver.calls[0].Args) != `{"path":"a.txt"}` {
		t.Fatalf("approver args = %s", approver.calls[0].Args)
	}
}

func TestAuthorizeToolCall_Approved(t *testing.T) {
	tool := &approvalStubTool{name: "edit_file", requiresApproval: true}
	reg, _ := newApprovalRegistry(t, tool)
	approver := &recordingApprover{allowed: true}

	denied, err := authorizeToolCall(context.Background(), approver, reg, gateway.ToolCall{
		Function: gateway.FunctionCall{Name: "edit_file", Arguments: `{}`},
	})
	if err != nil {
		t.Fatalf("authorizeToolCall: %v", err)
	}
	if denied != "" {
		t.Fatalf("approved call must not produce deny payload, got %q", denied)
	}
}

func TestAuthorizeToolCall_SkipsReadOnlyTools(t *testing.T) {
	tool := &approvalStubTool{name: "read_file", requiresApproval: false}
	reg, _ := newApprovalRegistry(t, tool)
	approver := &recordingApprover{allowed: false}

	denied, err := authorizeToolCall(context.Background(), approver, reg, gateway.ToolCall{
		Function: gateway.FunctionCall{Name: "read_file", Arguments: `{}`},
	})
	if err != nil {
		t.Fatalf("authorizeToolCall: %v", err)
	}
	if denied != "" {
		t.Fatalf("read-only tool must run without approval, got %q", denied)
	}
	if len(approver.calls) != 0 {
		t.Fatalf("approver must not be called for read-only tools, got %+v", approver.calls)
	}
}

func TestAuthorizeToolCall_NilApproverAllowsEverything(t *testing.T) {
	tool := &approvalStubTool{name: "write_file", requiresApproval: true}
	reg, _ := newApprovalRegistry(t, tool)

	denied, err := authorizeToolCall(context.Background(), nil, reg, gateway.ToolCall{
		Function: gateway.FunctionCall{Name: "write_file", Arguments: `{}`},
	})
	if err != nil {
		t.Fatalf("authorizeToolCall: %v", err)
	}
	if denied != "" {
		t.Fatalf("nil approver must allow the call, got %q", denied)
	}
}

func TestAuthorizeToolCall_ApproverError(t *testing.T) {
	tool := &approvalStubTool{name: "write_file", requiresApproval: true}
	reg, _ := newApprovalRegistry(t, tool)
	approver := &recordingApprover{err: errors.New("stdin broken")}

	if _, err := authorizeToolCall(context.Background(), approver, reg, gateway.ToolCall{
		Function: gateway.FunctionCall{Name: "write_file", Arguments: `{}`},
	}); err == nil {
		t.Fatal("approver error must propagate, got nil")
	}
}

func TestAuthorizeToolCall_CanceledContext(t *testing.T) {
	tool := &approvalStubTool{name: "write_file", requiresApproval: true}
	reg, _ := newApprovalRegistry(t, tool)
	approver := &recordingApprover{allowed: true}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := authorizeToolCall(ctx, approver, reg, gateway.ToolCall{
		Function: gateway.FunctionCall{Name: "write_file", Arguments: `{}`},
	}); err == nil {
		t.Fatal("canceled context must stop before approval, got nil")
	}
	if len(approver.calls) != 0 {
		t.Fatalf("approver must not be called on canceled context, got %+v", approver.calls)
	}
}

func TestApprovalRequest_Summary(t *testing.T) {
	req := ApprovalRequest{
		ToolName: "write_file",
		Args:     json.RawMessage(`{"content":"line 1\nline 2","path":"docs/a.md","append":true}`),
	}
	summary := req.Summary()

	for _, want := range []string{"Инструмент: write_file", "path:", "docs/a.md", "content:", "  line 1", "  line 2", "append: true"} {
		if !strings.Contains(summary, want) {
			t.Errorf("summary missing %q:\n%s", want, summary)
		}
	}
	if strings.Index(summary, "path:") > strings.Index(summary, "content:") {
		t.Errorf("path must be listed before content:\n%s", summary)
	}
}

func TestApprovalRequest_SummaryTruncatesLongText(t *testing.T) {
	content := strings.Repeat("длинная строка\n", summaryMaxLines+10)
	req := ApprovalRequest{ToolName: "write_file", Args: json.RawMessage(`{"path":"a.txt","content":` + mustJSON(t, content) + `}`)}

	summary := req.Summary()
	if !strings.Contains(summary, "(обрезано)") {
		t.Fatalf("summary should mention truncation:\n%s", summary)
	}
	if strings.Count(summary, "длинная строка") != summaryMaxLines {
		t.Fatalf("summary should keep exactly %d lines, got %d", summaryMaxLines, strings.Count(summary, "длинная строка"))
	}
}

func TestApprovalRequest_SummaryInvalidArgs(t *testing.T) {
	req := ApprovalRequest{ToolName: "write_file", Args: json.RawMessage(`not-json`)}
	summary := req.Summary()
	if !strings.Contains(summary, "Аргументы: not-json") {
		t.Fatalf("summary = %q", summary)
	}
}

func mustJSON(t *testing.T, value string) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return string(data)
}
