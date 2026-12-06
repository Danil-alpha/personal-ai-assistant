package reminders

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"personal-ai-assistant/internal/store"
)

type stubStore struct {
	mu          sync.Mutex
	tasks       []store.Task
	done        []int64
	failed      []int64
	rescheduled map[int64]time.Time
}

func (s *stubStore) ClaimDueReminders(ctx context.Context, sourceChannel string, limit int) ([]store.Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.tasks
	s.tasks = nil
	return out, nil
}

func (s *stubStore) MarkTaskDone(ctx context.Context, taskID int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.done = append(s.done, taskID)
	return nil
}

func (s *stubStore) MarkTaskFailed(ctx context.Context, taskID int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failed = append(s.failed, taskID)
	return nil
}

func (s *stubStore) RescheduleTask(ctx context.Context, taskID int64, runAt time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.rescheduled == nil {
		s.rescheduled = make(map[int64]time.Time)
	}
	s.rescheduled[taskID] = runAt
	return nil
}

func reminderTask(id int64, runAt, createdAt time.Time, text string) store.Task {
	payload, err := json.Marshal(Payload{Text: text, ChatID: 42})
	if err != nil {
		panic(err)
	}
	return store.Task{
		ID:            id,
		SourceChannel: ChannelTelegram,
		Kind:          store.TaskKindReminder,
		Payload:       payload,
		RunAt:         runAt,
		CreatedAt:     createdAt,
	}
}

func newTestPoller(st *stubStore, notifier Notifier) *Poller {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	return NewPoller(st, notifier, ChannelTelegram, logger)
}

func TestPollerDeliversDueReminders(t *testing.T) {
	st := &stubStore{}
	var mu sync.Mutex
	var delivered []string
	notifier := NotifierFunc(func(ctx context.Context, chatID int64, text string) error {
		if chatID != 42 {
			t.Errorf("notify chatID = %d, want 42", chatID)
		}
		mu.Lock()
		defer mu.Unlock()
		delivered = append(delivered, text)
		return nil
	})

	fresh := reminderTask(1, time.Now().Add(-5*time.Second), time.Now().Add(-2*time.Minute), "позвонить маме")
	late := reminderTask(2, time.Now().Add(-3*time.Hour), time.Now().Add(-4*time.Hour), "полить цветы")
	st.tasks = []store.Task{fresh, late}

	newTestPoller(st, notifier).pollOnce(context.Background())

	mu.Lock()
	defer mu.Unlock()
	if len(delivered) != 2 {
		t.Fatalf("delivered = %d messages, want 2: %q", len(delivered), delivered)
	}
	if !strings.Contains(delivered[0], "позвонить маме") || strings.Contains(delivered[0], "опоздан") {
		t.Fatalf("fresh reminder text = %q, want text without the late note", delivered[0])
	}
	if !strings.Contains(delivered[1], "опоздан") || !strings.Contains(delivered[1], "полить цветы") {
		t.Fatalf("late reminder text = %q, want the text and the late note", delivered[1])
	}
	if len(st.done) != 2 || len(st.failed) != 0 || len(st.rescheduled) != 0 {
		t.Fatalf("done=%v failed=%v rescheduled=%v", st.done, st.failed, st.rescheduled)
	}
}

func TestPollerRetriesFailedDelivery(t *testing.T) {
	st := &stubStore{}
	notifier := NotifierFunc(func(ctx context.Context, chatID int64, text string) error {
		return errors.New("network down")
	})

	recent := reminderTask(1, time.Now().Add(-time.Minute), time.Now().Add(-2*time.Minute), "свежая")
	aged := reminderTask(2, time.Now().Add(-time.Minute), time.Now().Add(-25*time.Hour), "старая")
	st.tasks = []store.Task{recent, aged}

	newTestPoller(st, notifier).pollOnce(context.Background())

	if len(st.rescheduled) != 1 {
		t.Fatalf("rescheduled = %v, want only task 1", st.rescheduled)
	}
	if next, ok := st.rescheduled[1]; !ok || !next.After(time.Now()) {
		t.Fatalf("task 1 reschedule = %v, want a moment in the future", st.rescheduled[1])
	}
	if len(st.failed) != 1 || st.failed[0] != 2 {
		t.Fatalf("failed = %v, want only aged task 2", st.failed)
	}
	if len(st.done) != 0 {
		t.Fatalf("done = %v, want none", st.done)
	}
}
