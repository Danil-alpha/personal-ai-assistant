package main

import (
	"bufio"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"personal-ai-assistant/internal/agent"
)

func newTestApprover(input string) (*interactiveApprover, *strings.Builder) {
	out := &strings.Builder{}
	return newInteractiveApprover(bufio.NewReader(strings.NewReader(input)), out), out
}

func sampleRequest() agent.ApprovalRequest {
	return agent.ApprovalRequest{
		ToolName: "write_file",
		Args:     json.RawMessage(`{"path":"docs/a.md","content":"# Заголовок\n"}`),
	}
}

func TestInteractiveApprover_Yes(t *testing.T) {
	approver, out := newTestApprover("y\n")

	allowed, err := approver.Approve(context.Background(), sampleRequest())
	if err != nil {
		t.Fatalf("Approve: %v", err)
	}
	if !allowed {
		t.Fatal("expected approval for y")
	}
	for _, want := range []string{"Подтверждение изменения", "write_file", "docs/a.md", "# Заголовок", "Разрешить?"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("prompt missing %q:\n%s", want, out.String())
		}
	}
}

func TestInteractiveApprover_NoAndEnter(t *testing.T) {
	for _, input := range []string{"n\n", "\n", "нет\n", "no\n"} {
		approver, _ := newTestApprover(input)
		allowed, err := approver.Approve(context.Background(), sampleRequest())
		if err != nil {
			t.Fatalf("Approve(%q): %v", input, err)
		}
		if allowed {
			t.Errorf("Approve(%q): expected denial", input)
		}
	}
}

func TestInteractiveApprover_AllowAllSkipsFurtherPrompts(t *testing.T) {
	approver, out := newTestApprover("a\n")

	for i := 0; i < 2; i++ {
		allowed, err := approver.Approve(context.Background(), sampleRequest())
		if err != nil {
			t.Fatalf("Approve #%d: %v", i, err)
		}
		if !allowed {
			t.Fatalf("Approve #%d: expected approval", i)
		}
	}
	if strings.Count(out.String(), "Разрешить?") != 1 {
		t.Fatalf("second call must not prompt again:\n%s", out.String())
	}
}

func TestInteractiveApprover_RetriesOnUnknownAnswer(t *testing.T) {
	approver, out := newTestApprover("maybe\ny\n")

	allowed, err := approver.Approve(context.Background(), sampleRequest())
	if err != nil {
		t.Fatalf("Approve: %v", err)
	}
	if !allowed {
		t.Fatal("expected approval after retry")
	}
	if !strings.Contains(out.String(), "Введите y, a или n.") {
		t.Fatalf("expected hint for unknown answer:\n%s", out.String())
	}
}

func TestInteractiveApprover_EOFIsDenial(t *testing.T) {
	approver, _ := newTestApprover("")

	allowed, err := approver.Approve(context.Background(), sampleRequest())
	if err != nil {
		t.Fatalf("Approve on EOF: unexpected error %v", err)
	}
	if allowed {
		t.Fatal("EOF must be treated as denial")
	}
}

func TestInteractiveApprover_CanceledContext(t *testing.T) {
	approver, _ := newTestApprover("y\n")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if _, err := approver.Approve(ctx, sampleRequest()); err == nil {
		t.Fatal("canceled context: expected error, got nil")
	}
}
