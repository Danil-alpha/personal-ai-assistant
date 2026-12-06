package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"personal-ai-assistant/internal/gateway"
	"personal-ai-assistant/internal/store"
	"personal-ai-assistant/internal/tools"
)

type fakeRecaller struct {
	calls int
	err   error
}

func (f *fakeRecaller) Recall(_ context.Context, _, _ string) ([]store.Memory, error) {
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	return []store.Memory{{
		ID:        1,
		Content:   "Для БД используем pgx",
		CreatedAt: time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC),
	}}, nil
}

// newScriptedGateway возвращает клиент шлюза, который на первый запрос отвечает
// вызовом get_current_time, а на остальные - финальным ответом.
func newScriptedGateway(t *testing.T) (*gateway.Client, func() []gateway.ChatRequest) {
	t.Helper()

	var mu sync.Mutex
	var requests []gateway.ChatRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req gateway.ChatRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode chat request: %v", err)
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}

		mu.Lock()
		requests = append(requests, req)
		first := len(requests) == 1
		mu.Unlock()

		message := gateway.Message{Role: "assistant", Content: "done"}
		if first {
			message = gateway.Message{
				Role: "assistant",
				ToolCalls: []gateway.ToolCall{{
					ID:       "call_1",
					Type:     "function",
					Function: gateway.FunctionCall{Name: "get_current_time", Arguments: "{}"},
				}},
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{"message": message, "finish_reason": "stop"}},
			"usage":   map[string]int{"prompt_tokens": 1, "completion_tokens": 1, "total_tokens": 2},
		})
	}))
	t.Cleanup(server.Close)

	return gateway.NewClient(server.URL, "test-key"), func() []gateway.ChatRequest {
		mu.Lock()
		defer mu.Unlock()
		return requests
	}
}

// newTestStore подключается к БД из TEST_DATABASE_URL и создаёт id тестового пользователя,
// сессии которого удаляются после теста. Без переменной тест пропускается.
func newTestStore(t *testing.T) (*store.Store, string) {
	t.Helper()
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	st, err := store.New(ctx, databaseURL)
	if err != nil {
		t.Fatalf("connect to test database: %v", err)
	}
	t.Cleanup(st.Close)

	userID := fmt.Sprintf("test-agent-%d", time.Now().UnixNano())
	t.Cleanup(func() {
		conn, err := pgx.Connect(context.Background(), databaseURL)
		if err != nil {
			t.Errorf("cleanup %s: %v", userID, err)
			return
		}
		defer conn.Close(context.Background())
		if _, err := conn.Exec(context.Background(), `DELETE FROM sessions WHERE user_id = $1`, userID); err != nil {
			t.Errorf("cleanup %s: %v", userID, err)
		}
	})
	return st, userID
}

func TestRunTurn_MemoryRecall(t *testing.T) {
	created := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	recalled := "- Для БД используем pgx (" + created.In(time.Local).Format("2006-01-02") + ")"

	cases := []struct {
		name      string
		recaller  Recaller
		wantBlock bool
	}{
		{name: "injected once per turn", recaller: &fakeRecaller{}, wantBlock: true},
		{name: "recall failure does not fail turn", recaller: &fakeRecaller{err: errors.New("gateway down")}},
		{name: "disabled without recaller"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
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
			gw, requests := newScriptedGateway(t)
			runner := NewRunner(Config{Model: "test", SystemPrompt: "base prompt"}, st, gw, registry, tc.recaller, nil)

			res, err := runner.RunTurn(ctx, sess.ID, "какая у меня СУБД?")
			if err != nil {
				t.Fatalf("RunTurn: %v", err)
			}
			if res.Reply != "done" || res.Steps != 2 {
				t.Fatalf("result = %+v, want reply done in 2 steps", res)
			}

			for i, req := range requests() {
				if len(req.Messages) == 0 || req.Messages[0].Role != "system" {
					t.Fatalf("step %d: first message is not a system message", i+1)
				}
				got := req.Messages[0].Content
				if !strings.HasPrefix(got, "base prompt") {
					t.Errorf("step %d: system prompt lost its base:\n%s", i+1, got)
				}
				if has := strings.Contains(got, recalled); has != tc.wantBlock {
					t.Errorf("step %d: system prompt contains recalled memory = %v, want %v:\n%s", i+1, has, tc.wantBlock, got)
				}
			}

			if f, ok := tc.recaller.(*fakeRecaller); ok && f.calls != 1 {
				t.Errorf("Recall called %d times, want 1 per turn", f.calls)
			}

			stored, err := st.ListMessages(ctx, sess.ID, 50)
			if err != nil {
				t.Fatalf("ListMessages: %v", err)
			}
			for _, m := range stored {
				if strings.Contains(m.Content, "## Воспоминания") {
					t.Errorf("memory block was persisted in messages: %q", m.Content)
				}
			}
		})
	}
}
