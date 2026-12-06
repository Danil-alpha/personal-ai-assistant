package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"personal-ai-assistant/internal/gateway"
	"personal-ai-assistant/internal/tools"
)

// ApprovalRequest - запрос на подтверждение вызова инструмента, меняющего состояние.
type ApprovalRequest struct {
	ToolName string
	Args     json.RawMessage
}

// Approver решает, разрешать ли выполнение инструмента, меняющего состояние.
// Возвращает false, если пользователь отказал; ошибка прерывает ход агента.
type Approver interface {
	Approve(ctx context.Context, req ApprovalRequest) (bool, error)
}

// ApproveFunc позволяет использовать функцию в качестве Approver.
type ApproveFunc func(ctx context.Context, req ApprovalRequest) (bool, error)

// Approve реализует Approver.
func (f ApproveFunc) Approve(ctx context.Context, req ApprovalRequest) (bool, error) {
	return f(ctx, req)
}

// approvalDeniedPayload - ответ инструмента, который пользователь отказался выполнять.
func approvalDeniedPayload(call gateway.ToolCall) string {
	return fmt.Sprintf(`{"error":"tool call %q denied by user"}`, call.Function.Name)
}

// authorizeToolCall проверяет, разрешено ли выполнять вызов.
// Возвращает пустую строку, если подтверждение не требуется или получено,
// иначе - текст tool-сообщения об отказе.
func authorizeToolCall(ctx context.Context, approver Approver, registry *tools.Registry, call gateway.ToolCall) (string, error) {
	if approver == nil || registry == nil || !registry.RequiresApproval(call.Function.Name) {
		return "", nil
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}

	allowed, err := approver.Approve(ctx, ApprovalRequest{
		ToolName: call.Function.Name,
		Args:     json.RawMessage(call.Function.Arguments),
	})
	if err != nil {
		return "", err
	}
	if allowed {
		return "", nil
	}
	return approvalDeniedPayload(call), nil
}

const (
	summaryMaxLines = 12
	summaryMaxChars = 1200
)

// Summary возвращает читаемое описание запроса для показа пользователю:
// имя инструмента и аргументы, длинные тексты обрезаются.
func (r ApprovalRequest) Summary() string {
	var out strings.Builder
	fmt.Fprintf(&out, "Инструмент: %s\n", r.ToolName)

	var args map[string]json.RawMessage
	if err := json.Unmarshal(r.Args, &args); err != nil || len(args) == 0 {
		fmt.Fprintf(&out, "Аргументы: %s\n", strings.TrimSpace(string(r.Args)))
		return out.String()
	}

	keys := make([]string, 0, len(args))
	for key := range args {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for i, key := range keys {
		if key == "path" {
			keys[0], keys[i] = keys[i], keys[0]
			break
		}
	}

	for _, key := range keys {
		var text string
		if json.Unmarshal(args[key], &text) == nil {
			fmt.Fprintf(&out, "%s:\n%s\n", key, indentLines(previewText(text)))
			continue
		}
		fmt.Fprintf(&out, "%s: %s\n", key, strings.TrimSpace(string(args[key])))
	}
	return out.String()
}

// previewText обрезает текст до summaryMaxLines строк и summaryMaxChars символов.
func previewText(text string) string {
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	truncated := false
	if len(lines) > summaryMaxLines {
		lines = lines[:summaryMaxLines]
		truncated = true
	}
	for i, line := range lines {
		if len([]rune(line)) > 160 {
			runes := []rune(line)
			lines[i] = string(runes[:160]) + "…"
		}
	}
	out := strings.Join(lines, "\n")
	if len([]rune(out)) > summaryMaxChars {
		out = string([]rune(out)[:summaryMaxChars]) + "…"
		truncated = true
	}
	if truncated {
		out += "\n… (обрезано)"
	}
	return out
}

func indentLines(text string) string {
	lines := strings.Split(text, "\n")
	for i := range lines {
		lines[i] = "  " + lines[i]
	}
	return strings.Join(lines, "\n")
}
