package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"personal-ai-assistant/internal/gateway"
	"personal-ai-assistant/internal/store"
	"personal-ai-assistant/internal/tools"
)

func TestTrimHistory(t *testing.T) {
	message := func(id int64, role string) store.Message {
		return store.Message{ID: id, Role: role}
	}
	history := []store.Message{
		message(1, "user"), message(2, "assistant"), message(3, "tool"),
		message(4, "user"), message(5, "assistant"), message(6, "tool"),
	}

	if got := trimHistory(history, 10); len(got) != 6 {
		t.Fatalf("history within limit = %d messages, want all 6", len(got))
	}
	// Граница прошла по связке «вызов инструмента - результат»: осиротевшие результаты отбрасываются.
	got := trimHistory(history, 4)
	if len(got) != 3 || got[0].ID != 4 || got[1].ID != 5 || got[2].ID != 6 {
		t.Fatalf("trimmed history = %+v, want messages 4..6", got)
	}
}

func TestRenderSummaryInput(t *testing.T) {
	got := renderSummaryInput(" прошлое ", []store.Message{
		{Role: "user", Content: " вопрос "},
		{Role: "assistant"},
		{Role: "tool", Content: "огромный результат инструмента"},
		{Role: "assistant", Content: "ответ"},
	})
	want := "Предыдущее саммари:\nпрошлое\n\nНовые сообщения:\n[user] вопрос\n[assistant] ответ\n"
	if got != want {
		t.Fatalf("renderSummaryInput() =\n%s\nwant:\n%s", got, want)
	}
}

// newCompactionGateway отвечает на запрос сжатия (без инструментов) константой, а на ход - финальным ответом.
// Возвращает число запросов сжатия и последний запрос хода.
func newCompactionGateway(t *testing.T, failSummaries bool) (*gateway.Client, func() (lastChat gateway.ChatRequest, summaries int)) {
	t.Helper()

	var mu sync.Mutex
	var state struct {
		summaries int
		lastChat  gateway.ChatRequest
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req gateway.ChatRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode chat request: %v", err)
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}

		content := "done"
		mu.Lock()
		if len(req.Tools) == 0 {
			state.summaries++
		} else {
			state.lastChat = req
		}
		mu.Unlock()

		if len(req.Tools) == 0 {
			if failSummaries {
				http.Error(w, "gateway down", http.StatusInternalServerError)
				return
			}
			content = "SUMMARY"
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{"message": gateway.Message{Role: "assistant", Content: content}}},
		})
	}))
	t.Cleanup(server.Close)

	return gateway.NewClient(server.URL, "test-key"), func() (gateway.ChatRequest, int) {
		mu.Lock()
		defer mu.Unlock()
		return state.lastChat, state.summaries
	}
}

func TestCompactHistory(t *testing.T) {
	st, userID := newTestStore(t)
	ctx := context.Background()
	sess, err := st.CreateSession(ctx, userID, "cli")
	if err != nil {
		t.Fatalf("create session: %v", err)
	}

	// 12 сообщений: user, assistant, user, ... Порог 10, хвост 5 попадает на assistant,
	// поэтому граница сдвигается назад до user с индексом 6.
	var ids []int64
	for i := 1; i <= 6; i++ {
		for _, m := range []struct{ role, content string }{
			{"user", fmt.Sprintf("u%d", i)},
			{"assistant", fmt.Sprintf("a%d", i)},
		} {
			id, err := st.AppendMessage(ctx, store.Message{SessionID: sess.ID, Role: m.role, Content: m.content})
			if err != nil {
				t.Fatalf("append %s: %v", m.content, err)
			}
			ids = append(ids, id)
		}
	}

	registry, err := tools.NewRegistry(t.TempDir())
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	gw, gatewayState := newCompactionGateway(t, false)
	runner := NewRunner(Config{
		Model:        "test",
		SystemPrompt: "base prompt",
		Summary:      SummaryConfig{Enabled: true, AfterMessages: 10, KeepRecent: 5},
	}, st, gw, registry, nil, nil)

	runner.CompactHistory(ctx, sess.ID)

	got, err := st.GetSession(ctx, sess.ID)
	if err != nil {
		t.Fatalf("GetSession: %v", err)
	}
	if got.Summary != "SUMMARY" || got.SummaryCutoffID != ids[5] {
		t.Fatalf("session after compaction = summary %q cutoff %d, want %q cutoff %d",
			got.Summary, got.SummaryCutoffID, "SUMMARY", ids[5])
	}

	// Следующий ход: саммари уходит в системном промпте, сжатые сообщения - нет.
	res, err := runner.RunTurn(ctx, sess.ID, "новый вопрос")
	if err != nil {
		t.Fatalf("RunTurn: %v", err)
	}
	if res.Reply != "done" {
		t.Fatalf("reply = %q, want done", res.Reply)
	}

	lastChat, _ := gatewayState()
	if len(lastChat.Messages) == 0 || lastChat.Messages[0].Role != "system" ||
		!strings.Contains(lastChat.Messages[0].Content, "## Контекст предыдущих сообщений\nSUMMARY") {
		t.Fatalf("system prompt = %q, want it to carry the summary", lastChat.Messages)
	}
	sent := make(map[string]bool)
	for _, m := range lastChat.Messages {
		sent[m.Content] = true
	}
	if sent["u3"] || !sent["u4"] {
		t.Fatalf("sent contents = %v, want u4 without u3", sent)
	}

	// После хода ниже порога: повторное сжатие ничего не делает.
	runner.CompactHistory(ctx, sess.ID)
	if _, summaries := gatewayState(); summaries != 1 {
		t.Fatalf("compaction ran again below threshold: %d summary requests", summaries)
	}
}

func TestCompactHistoryFailureIsNotFatal(t *testing.T) {
	st, userID := newTestStore(t)
	ctx := context.Background()
	sess, err := st.CreateSession(ctx, userID, "cli")
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	for i := 1; i <= 6; i++ {
		for _, role := range []string{"user", "assistant"} {
			if _, err := st.AppendMessage(ctx, store.Message{SessionID: sess.ID, Role: role, Content: role}); err != nil {
				t.Fatalf("append message: %v", err)
			}
		}
	}

	registry, err := tools.NewRegistry(t.TempDir())
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	gw, _ := newCompactionGateway(t, true)
	runner := NewRunner(Config{
		Model:   "test",
		Summary: SummaryConfig{Enabled: true, AfterMessages: 10, KeepRecent: 5},
	}, st, gw, registry, nil, nil)

	runner.CompactHistory(ctx, sess.ID)

	got, err := st.GetSession(ctx, sess.ID)
	if err != nil {
		t.Fatalf("GetSession: %v", err)
	}
	if got.Summary != "" || got.SummaryCutoffID != 0 {
		t.Fatalf("failed compaction changed session: summary %q cutoff %d", got.Summary, got.SummaryCutoffID)
	}
}
