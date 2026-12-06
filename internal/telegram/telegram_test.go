package telegram

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"personal-ai-assistant/internal/agent"
)

// request - разобранный вызов Bot API, который увидел тестовый сервер.
type recordedCall struct {
	method string
	body   map[string]any
}

// fakeAPI поднимает локальный сервер, отвечающий как Telegram Bot API.
// handler получает метод и тело запроса, а возвращает JSON результата.
type fakeAPI struct {
	*httptest.Server
	mu    sync.Mutex
	calls []recordedCall
}

func newFakeAPI(t *testing.T, handler func(method string, body map[string]any) any) *fakeAPI {
	t.Helper()

	api := &fakeAPI{}
	api.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read request body: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}

		// Путь вида /bot<token>/<method>: метод - последний сегмент.
		segments := strings.Split(strings.TrimSuffix(r.URL.Path, "/"), "/")
		method := segments[len(segments)-1]

		body := map[string]any{}
		if len(raw) > 0 {
			if err := json.Unmarshal(raw, &body); err != nil {
				t.Errorf("unmarshal %s body: %v", method, err)
			}
		}

		api.mu.Lock()
		api.calls = append(api.calls, recordedCall{method: method, body: body})
		api.mu.Unlock()

		result := handler(method, body)
		w.Header().Set("Content-Type", "application/json")
		if apiErr, ok := result.(*APIError); ok {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":          false,
				"error_code":  apiErr.Code,
				"description": apiErr.Description,
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": result})
	}))
	t.Cleanup(api.Close)
	return api
}

func (f *fakeAPI) client() *Client {
	c := NewClient("test-token")
	c.baseURL = f.URL
	c.httpClient = f.Server.Client()
	return c
}

// callsOf возвращает все запросы указанного метода.
func (f *fakeAPI) callsOf(method string) []recordedCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []recordedCall
	for _, c := range f.calls {
		if c.method == method {
			out = append(out, c)
		}
	}
	return out
}

func (f *fakeAPI) lastCall(t *testing.T, method string) recordedCall {
	t.Helper()
	calls := f.callsOf(method)
	if len(calls) == 0 {
		t.Fatalf("no %s calls recorded", method)
	}
	return calls[len(calls)-1]
}

func TestClient_SendMessageSplitsLongText(t *testing.T) {
	api := newFakeAPI(t, func(string, map[string]any) any {
		return map[string]any{"message_id": 42}
	})
	client := api.client()

	long := strings.Repeat("абвгд ", 1200) // ~7200 символов, то есть две части
	id, err := client.SendMessage(context.Background(), SendMessageParams{ChatID: 7, Text: long})
	if err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	if id != 42 {
		t.Fatalf("message id = %d, want 42", id)
	}

	calls := api.callsOf("sendMessage")
	if len(calls) < 2 {
		t.Fatalf("expected text to be split into several messages, got %d", len(calls))
	}
	for i, call := range calls {
		text, _ := call.body["text"].(string)
		if n := len([]rune(text)); n > maxMessageChars {
			t.Errorf("part %d has %d runes, limit is %d", i, n, maxMessageChars)
		}
		if call.body["chat_id"] != float64(7) {
			t.Errorf("part %d chat_id = %v", i, call.body["chat_id"])
		}
	}
}

func TestClient_SendMessageRejectsEmptyText(t *testing.T) {
	api := newFakeAPI(t, func(string, map[string]any) any { return map[string]any{"message_id": 1} })
	if _, err := api.client().SendMessage(context.Background(), SendMessageParams{ChatID: 1, Text: "   "}); err == nil {
		t.Fatal("expected error for empty text")
	}
}

func TestClient_AttachesKeyboardToLastChunk(t *testing.T) {
	api := newFakeAPI(t, func(string, map[string]any) any { return map[string]any{"message_id": 5} })
	markup := &InlineKeyboard{InlineKeyboard: [][]InlineButton{{{Text: "ok", CallbackData: "appr:x:allow"}}}}

	if _, err := api.client().SendMessage(context.Background(), SendMessageParams{
		ChatID:      1,
		Text:        strings.Repeat("слово ", 1500),
		ReplyMarkup: markup,
	}); err != nil {
		t.Fatalf("SendMessage: %v", err)
	}

	calls := api.callsOf("sendMessage")
	for i, call := range calls {
		_, hasMarkup := call.body["reply_markup"]
		if i == len(calls)-1 && !hasMarkup {
			t.Error("last chunk must carry the inline keyboard")
		}
		if i != len(calls)-1 && hasMarkup {
			t.Errorf("chunk %d must not carry the keyboard", i)
		}
	}
}

func TestClient_GetUpdatesParsesPayload(t *testing.T) {
	api := newFakeAPI(t, func(method string, body map[string]any) any {
		if method != "getUpdates" {
			return []Update{}
		}
		return []Update{{
			UpdateID: 11,
			Message: &Message{
				MessageID: 3,
				Text:      "/start",
				Chat:      Chat{ID: 100, Type: "private"},
				From:      &User{ID: 100, Username: "dev"},
			},
		}}
	})

	updates, err := api.client().GetUpdates(context.Background(), 11, 5*time.Second)
	if err != nil {
		t.Fatalf("GetUpdates: %v", err)
	}
	if len(updates) != 1 || updates[0].Message == nil || updates[0].Message.Text != "/start" {
		t.Fatalf("unexpected updates: %+v", updates)
	}

	body := api.lastCall(t, "getUpdates").body
	if body["offset"] != float64(11) {
		t.Errorf("offset = %v, want 11", body["offset"])
	}
	if body["timeout"] != float64(5) {
		t.Errorf("timeout = %v, want 5", body["timeout"])
	}
}

func TestClient_APIErrorIsTyped(t *testing.T) {
	api := newFakeAPI(t, func(string, map[string]any) any {
		return &APIError{Code: 409, Description: "Conflict: terminated by other getUpdates request"}
	})

	_, err := api.client().GetUpdates(context.Background(), 0, time.Second)
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("expected *APIError, got %v", err)
	}
	if apiErr.Code != 409 {
		t.Errorf("code = %d, want 409", apiErr.Code)
	}
}

func TestClient_EditMessageTextIgnoresNotModified(t *testing.T) {
	api := newFakeAPI(t, func(string, map[string]any) any {
		return &APIError{Code: 400, Description: "Bad Request: message is not modified"}
	})

	if err := api.client().EditMessageText(context.Background(), 1, 2, "текст", nil); err != nil {
		t.Fatalf("not modified must be treated as success: %v", err)
	}
}

func TestClient_EditMessageTextPropagatesOtherErrors(t *testing.T) {
	api := newFakeAPI(t, func(string, map[string]any) any {
		return &APIError{Code: 400, Description: "Bad Request: message to edit not found"}
	})

	if err := api.client().EditMessageText(context.Background(), 1, 2, "текст", nil); err == nil {
		t.Fatal("expected error for missing message")
	}
}

func TestClient_AnswerCallbackQueryTruncatesText(t *testing.T) {
	api := newFakeAPI(t, func(string, map[string]any) any { return true })

	if err := api.client().AnswerCallbackQuery(context.Background(), "cb", strings.Repeat("я", 500)); err != nil {
		t.Fatalf("AnswerCallbackQuery: %v", err)
	}
	body := api.lastCall(t, "answerCallbackQuery").body
	if body["callback_query_id"] != "cb" {
		t.Errorf("callback_query_id = %v", body["callback_query_id"])
	}
	if n := len([]rune(body["text"].(string))); n > 200 {
		t.Errorf("text has %d runes, want <= 200", n)
	}
}

func TestChatIDContext(t *testing.T) {
	if got := ChatIDFromContext(context.Background()); got != 0 {
		t.Fatalf("empty context id = %d, want 0", got)
	}
	ctx := WithChatID(context.Background(), 555)
	if got := ChatIDFromContext(ctx); got != 555 {
		t.Fatalf("id = %d, want 555", got)
	}
}

func TestApprover_AllowViaCallback(t *testing.T) {
	api := newFakeAPI(t, func(method string, _ map[string]any) any {
		if method == "sendMessage" {
			return map[string]any{"message_id": 77}
		}
		return true
	})
	approver := NewChannelApprover(api.client(), 2*time.Second, nil)

	type outcome struct {
		allowed bool
		err     error
	}
	done := make(chan outcome, 1)
	ctx := WithChatID(context.Background(), 10)
	go func() {
		allowed, err := approver.Approve(ctx, agent.ApprovalRequest{
			ToolName: "write_file",
			Args:     json.RawMessage(`{"path":"README.md"}`),
		})
		done <- outcome{allowed: allowed, err: err}
	}()

	// Ждём, пока Approve отправит сообщение с кнопками и встанет в ожидание.
	waitFor(t, func() bool { return len(api.callsOf("sendMessage")) == 1 })
	// Проверяем сам формат кнопки, а не только то, что approver её узнаёт.
	data := callbackDataFrom(t, api.lastCall(t, "sendMessage"))
	if _, _, ok := parseCallbackData(data); !ok {
		t.Fatalf("callback data %q is invalid", data)
	}

	note, ours := approver.HandleCallback(context.Background(), CallbackQuery{ID: "cb1", Data: data})
	if !ours {
		t.Fatal("callback must belong to the approver")
	}
	if note != "Разрешено" {
		t.Errorf("note = %q", note)
	}

	select {
	case res := <-done:
		if res.err != nil {
			t.Fatalf("Approve: %v", res.err)
		}
		if !res.allowed {
			t.Fatal("expected approval")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Approve did not return after callback")
	}

	if got := approver.PendingCount(); got != 0 {
		t.Fatalf("pending = %d, want 0", got)
	}

	edit := api.lastCall(t, "editMessageText")
	if text, _ := edit.body["text"].(string); !strings.Contains(text, "Разрешено") {
		t.Errorf("final message text = %q", text)
	}
}

func TestApprover_DenyViaCallback(t *testing.T) {
	api := newFakeAPI(t, func(method string, _ map[string]any) any {
		if method == "sendMessage" {
			return map[string]any{"message_id": 78}
		}
		return true
	})
	approver := NewChannelApprover(api.client(), 2*time.Second, nil)

	done := make(chan bool, 1)
	go func() {
		allowed, _ := approver.Approve(WithChatID(context.Background(), 10), agent.ApprovalRequest{ToolName: "run_command"})
		done <- allowed
	}()

	waitFor(t, func() bool { return len(api.callsOf("sendMessage")) == 1 })
	id, _, _ := parseCallbackData(callbackDataFrom(t, api.lastCall(t, "sendMessage")))

	note, ours := approver.HandleCallback(context.Background(), CallbackQuery{ID: "cb2", Data: callbackData(id, "deny")})
	if !ours || note != "Отклонено" {
		t.Fatalf("unexpected callback result: ours=%v note=%q", ours, note)
	}

	select {
	case allowed := <-done:
		if allowed {
			t.Fatal("expected denial")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Approve did not return after denial callback")
	}
}

func TestApprover_TimeoutDenies(t *testing.T) {
	api := newFakeAPI(t, func(string, map[string]any) any { return map[string]any{"message_id": 9} })
	approver := NewChannelApprover(api.client(), 50*time.Millisecond, nil)

	allowed, err := approver.Approve(WithChatID(context.Background(), 1), agent.ApprovalRequest{ToolName: "write_file"})
	if allowed {
		t.Fatal("timeout must deny")
	}
	if !errors.Is(err, errApprovalTimeout) {
		t.Fatalf("err = %v, want errApprovalTimeout", err)
	}
}

func TestApprover_ContextCancellationDenies(t *testing.T) {
	api := newFakeAPI(t, func(string, map[string]any) any { return map[string]any{"message_id": 9} })
	approver := NewChannelApprover(api.client(), time.Minute, nil)

	ctx, cancel := context.WithTimeout(WithChatID(context.Background(), 1), 60*time.Millisecond)
	defer cancel()

	allowed, err := approver.Approve(ctx, agent.ApprovalRequest{ToolName: "write_file"})
	if allowed {
		t.Fatal("cancelled context must deny")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want DeadlineExceeded", err)
	}
}

func TestApprover_RequiresChatID(t *testing.T) {
	api := newFakeAPI(t, func(string, map[string]any) any { return map[string]any{"message_id": 9} })
	approver := NewChannelApprover(api.client(), time.Second, nil)

	if _, err := approver.Approve(context.Background(), agent.ApprovalRequest{ToolName: "write_file"}); err == nil {
		t.Fatal("expected error when chat id is missing")
	}
	if len(api.callsOf("sendMessage")) != 0 {
		t.Fatal("no message must be sent without chat id")
	}
}

func TestApprover_SecondClickIsRejected(t *testing.T) {
	api := newFakeAPI(t, func(method string, _ map[string]any) any {
		if method == "sendMessage" {
			return map[string]any{"message_id": 11}
		}
		return true
	})
	approver := NewChannelApprover(api.client(), time.Second, nil)

	go func() {
		_, _ = approver.Approve(WithChatID(context.Background(), 1), agent.ApprovalRequest{ToolName: "write_file"})
	}()
	waitFor(t, func() bool { return len(api.callsOf("sendMessage")) == 1 })
	id, _, _ := parseCallbackData(callbackDataFrom(t, api.lastCall(t, "sendMessage")))

	if note, _ := approver.HandleCallback(context.Background(), CallbackQuery{Data: callbackData(id, "allow")}); note != "Разрешено" {
		t.Fatalf("first click note = %q", note)
	}
	if note, _ := approver.HandleCallback(context.Background(), CallbackQuery{Data: callbackData(id, "deny")}); note != "Решение уже принято" {
		t.Fatalf("second click note = %q", note)
	}
}

func TestApprover_UnknownCallbackIsIgnored(t *testing.T) {
	api := newFakeAPI(t, func(string, map[string]any) any { return true })
	approver := NewChannelApprover(api.client(), time.Second, nil)

	if _, ours := approver.HandleCallback(context.Background(), CallbackQuery{Data: "random:payload"}); ours {
		t.Fatal("foreign callback must not be handled")
	}
	if note, ours := approver.HandleCallback(context.Background(), CallbackQuery{Data: callbackData("deadbeef", "allow")}); !ours || note != "Запрос уже неактуален" {
		t.Fatalf("stale callback: ours=%v note=%q", ours, note)
	}
}

func TestParseCallbackData(t *testing.T) {
	cases := []struct {
		data   string
		id     string
		action string
		ok     bool
	}{
		{"appr:abc:allow", "abc", "allow", true},
		{"appr:abc:deny", "abc", "deny", true},
		{"appr::allow", "", "", false},
		{"appr:abc:maybe", "", "", false},
		{"other:abc:allow", "", "", false},
		{"", "", "", false},
	}
	for _, tc := range cases {
		id, action, ok := parseCallbackData(tc.data)
		if ok != tc.ok || id != tc.id || action != tc.action {
			t.Errorf("parseCallbackData(%q) = (%q, %q, %v), want (%q, %q, %v)",
				tc.data, id, action, ok, tc.id, tc.action, tc.ok)
		}
	}
}

func TestBot_IsAllowed(t *testing.T) {
	bot := &Bot{allowed: map[int64]struct{}{100: {}}}
	cases := []struct {
		chatID int64
		from   *User
		want   bool
	}{
		{100, nil, true},
		{100, &User{ID: 999}, true},
		{200, &User{ID: 100}, true},
		{200, &User{ID: 300}, false},
		{200, nil, false},
	}
	for _, tc := range cases {
		if got := bot.isAllowed(tc.chatID, tc.from); got != tc.want {
			t.Errorf("isAllowed(%d, %+v) = %v, want %v", tc.chatID, tc.from, got, tc.want)
		}
	}
}

func TestBot_IsAllowedEmptyListOpensAccess(t *testing.T) {
	bot := &Bot{allowed: map[int64]struct{}{}}
	if !bot.isAllowed(42, nil) {
		t.Fatal("empty allow list must allow everyone")
	}
}

func TestNew_RejectsInvalidAllowedID(t *testing.T) {
	_, err := New(Options{
		Client:         NewClient("t"),
		Runner:         &agent.Runner{},
		Store:          nil,
		AllowedUserIDs: []string{"не-число"},
	})
	if err == nil {
		t.Fatal("expected error for invalid user id")
	}
}

func TestNew_RequiresDependencies(t *testing.T) {
	client := NewClient("t")
	runner := &agent.Runner{}

	if _, err := New(Options{Runner: runner}); err == nil {
		t.Error("expected error without client")
	}
	if _, err := New(Options{Client: client}); err == nil {
		t.Error("expected error without runner")
	}
}

func TestSplitMessage(t *testing.T) {
	if got := splitMessage("   ", 10); got != nil {
		t.Fatalf("blank text must yield no chunks, got %v", got)
	}
	if got := splitMessage("короткий", 100); len(got) != 1 || got[0] != "короткий" {
		t.Fatalf("short text must stay whole, got %v", got)
	}

	text := strings.Repeat("слово ", 10)
	chunks := splitMessage(text, 20)
	if len(chunks) < 2 {
		t.Fatalf("expected several chunks, got %v", chunks)
	}
	for _, chunk := range chunks {
		if n := len([]rune(chunk)); n > 20 {
			t.Errorf("chunk %q has %d runes", chunk, n)
		}
	}
	if strings.Join(chunks, " ") == "" {
		t.Fatal("chunks must not be empty")
	}

	// Длинное слово без пробелов всё равно режется по лимиту.
	longWord := strings.Repeat("я", 50)
	for _, chunk := range splitMessage(longWord, 20) {
		if n := len([]rune(chunk)); n > 20 {
			t.Errorf("chunk has %d runes, want <= 20", n)
		}
	}
}

func TestTruncateRunes(t *testing.T) {
	if got := truncateRunes("abc", 10); got != "abc" {
		t.Errorf("short string changed: %q", got)
	}
	got := truncateRunes("абвгд", 3)
	if len([]rune(got)) != 3 || !strings.HasSuffix(got, "…") {
		t.Errorf("truncateRunes = %q", got)
	}
	if got := truncateRunes("abc", 0); got != "abc" {
		t.Errorf("zero limit must keep string, got %q", got)
	}
}

// waitFor ждёт выполнения условия не дольше двух секунд.
func waitFor(t *testing.T, cond func() bool) bool {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return true
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal("condition was not met in time")
	return false
}

// callbackDataFrom достаёт callback_data первой кнопки из отправленного сообщения.
func callbackDataFrom(t *testing.T, call recordedCall) string {
	t.Helper()
	markup, ok := call.body["reply_markup"].(map[string]any)
	if !ok {
		t.Fatalf("message %v has no reply_markup", call.body)
	}
	rows, ok := markup["inline_keyboard"].([]any)
	if !ok || len(rows) == 0 {
		t.Fatalf("reply_markup has no rows: %v", markup)
	}
	first, ok := rows[0].([]any)
	if !ok || len(first) == 0 {
		t.Fatalf("keyboard row is empty: %v", rows)
	}
	button, ok := first[0].(map[string]any)
	if !ok {
		t.Fatalf("button is not an object: %v", first[0])
	}
	data, _ := button["callback_data"].(string)
	if data == "" {
		t.Fatalf("button has no callback_data: %v", button)
	}
	return data
}
