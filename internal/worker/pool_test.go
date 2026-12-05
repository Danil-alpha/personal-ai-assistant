package worker

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"personal-ai-assistant/internal/agent-tools"
	"personal-ai-assistant/internal/store"
)

type fakeQueueStore struct {
	mu      sync.Mutex
	tasks   map[int64]store.Task
	order   []int64
	claimed bool
	doneIDs []int64
	failIDs []int64
}

func (f *fakeQueueStore) RequeueRunningTasks(_ context.Context) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var count int64
	for id, t := range f.tasks {
		if t.Status == store.TaskStatusRunning {
			t.Status = store.TaskStatusPending
			f.tasks[id] = t
			count++
		}
	}
	return count, nil
}

func (f *fakeQueueStore) RescheduleTask(_ context.Context, taskID int64, runAt time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if t, ok := f.tasks[taskID]; ok {
		t.Status = store.TaskStatusPending
		t.RunAt = runAt
		f.tasks[taskID] = t
	}
	return nil
}

func newFakeQueueStore(items ...store.Task) *fakeQueueStore {
	tasks := make(map[int64]store.Task, len(items))
	order := make([]int64, 0, len(items))
	for _, it := range items {
		if it.Status == "" {
			it.Status = store.TaskStatusPending
		}
		tasks[it.ID] = it
		order = append(order, it.ID)
	}
	return &fakeQueueStore{
		tasks: tasks,
		order: order,
	}
}

func (f *fakeQueueStore) ClaimDueTasks(_ context.Context, limit int) ([]store.Task, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if f.claimed {
		return nil, nil
	}
	f.claimed = true

	var batch []store.Task
	for _, id := range f.order {
		if len(batch) >= limit {
			break
		}
		t := f.tasks[id]
		if t.Status == store.TaskStatusPending {
			t.Status = store.TaskStatusRunning
			f.tasks[id] = t
			batch = append(batch, t)
		}
	}
	return batch, nil
}

func (f *fakeQueueStore) MarkTaskDone(_ context.Context, taskID int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if t, ok := f.tasks[taskID]; ok {
		t.Status = store.TaskStatusDone
		f.tasks[idOrTaskID(taskID)] = t
	}
	f.doneIDs = append(f.doneIDs, taskID)
	return nil
}

func idOrTaskID(id int64) int64 {
	return id
}

func (f *fakeQueueStore) MarkTaskFailed(_ context.Context, taskID int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if t, ok := f.tasks[taskID]; ok {
		t.Status = store.TaskStatusFailed
		f.tasks[taskID] = t
	}
	f.failIDs = append(f.failIDs, taskID)
	return nil
}

func TestPool_ConcurrentExecutionAndStatuses(t *testing.T) {
	qStore := newFakeQueueStore(
		store.Task{ID: 1, Kind: store.TaskKindUserRequest, Payload: json.RawMessage(`{"prompt":"one"}`)},
		store.Task{ID: 2, Kind: store.TaskKindReminder, Payload: json.RawMessage(`{"prompt":"two"}`)},
		store.Task{ID: 3, Kind: store.TaskKindOSSAutonomous, Payload: json.RawMessage(`{"prompt":"three"}`)},
	)

	var active int32
	var maxActive int32
	allStarted := make(chan struct{})
	var startOnce sync.Once
	var startedCount int32

	handler := func(ctx context.Context, task store.Task) error {
		cur := atomic.AddInt32(&active, 1)
		for {
			prev := atomic.LoadInt32(&maxActive)
			if cur <= prev || atomic.CompareAndSwapInt32(&maxActive, prev, cur) {
				break
			}
		}

		if atomic.AddInt32(&startedCount, 1) == 3 {
			startOnce.Do(func() { close(allStarted) })
		}

		select {
		case <-allStarted:
		case <-time.After(300 * time.Millisecond):
		case <-ctx.Done():
			atomic.AddInt32(&active, -1)
			return ctx.Err()
		}

		time.Sleep(30 * time.Millisecond)
		atomic.AddInt32(&active, -1)

		if task.ID == 2 {
			return errors.New("simulated failure")
		}
		return nil
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	pool := NewPool(Config{
		Workers:      3,
		BatchSize:    3,
		PollInterval: 20 * time.Millisecond,
		TaskTimeout:  2 * time.Second,
	}, qStore, handler, nil)

	done := make(chan struct{})
	go func() {
		pool.Run(ctx)
		close(done)
	}()

	select {
	case <-allStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for concurrent workers to start tasks")
	}

	time.Sleep(100 * time.Millisecond)
	cancel()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("pool did not shut down cleanly")
	}

	if gotMax := atomic.LoadInt32(&maxActive); gotMax < 2 {
		t.Fatalf("expected concurrent execution across goroutines, max active workers = %d", gotMax)
	}

	qStore.mu.Lock()
	defer qStore.mu.Unlock()

	if qStore.tasks[1].Status != store.TaskStatusDone {
		t.Fatalf("task 1 status = %s, want %s", qStore.tasks[1].Status, store.TaskStatusDone)
	}
	if qStore.tasks[2].Status != store.TaskStatusFailed {
		t.Fatalf("task 2 status = %s, want %s", qStore.tasks[2].Status, store.TaskStatusFailed)
	}
	if qStore.tasks[3].Status != store.TaskStatusDone {
		t.Fatalf("task 3 status = %s, want %s", qStore.tasks[3].Status, store.TaskStatusDone)
	}
}

type fakeSessionProvider struct {
	createdUserID  string
	createdChannel string
	sessionID      string
}

func (f *fakeSessionProvider) GetOrCreateSession(_ context.Context, userID, channel string) (store.Session, error) {
	f.createdUserID = userID
	f.createdChannel = channel
	return store.Session{ID: f.sessionID, UserID: userID, ActiveChannel: channel}, nil
}

type fakeTurnExecutor struct {
	gotSessionID string
	gotInput     string
	err          error
}

func (f *fakeTurnExecutor) RunTurn(_ context.Context, sessionID, userInput string) (agent.TurnResult, error) {
	f.gotSessionID = sessionID
	f.gotInput = userInput
	if f.err != nil {
		return agent.TurnResult{}, f.err
	}
	return agent.TurnResult{Reply: "ok", Steps: 1}, nil
}

func TestNewAgentHandler_CreatesSessionAndRunsPrompt(t *testing.T) {
	sessions := &fakeSessionProvider{sessionID: "sess-123"}
	runner := &fakeTurnExecutor{}

	h := NewAgentHandler(sessions, runner, "local", nil)
	err := h(context.Background(), store.Task{
		ID:            10,
		SourceChannel: "cli",
		Kind:          store.TaskKindUserRequest,
		Payload:       json.RawMessage(`{"prompt":"Проверь статус проекта"}`),
	})
	if err != nil {
		t.Fatalf("unexpected handler error: %v", err)
	}

	if sessions.createdUserID != "local" || sessions.createdChannel != "cli" {
		t.Fatalf("unexpected session lookup: user=%q channel=%q", sessions.createdUserID, sessions.createdChannel)
	}
	if runner.gotSessionID != "sess-123" || runner.gotInput != "Проверь статус проекта" {
		t.Fatalf("unexpected RunTurn args: session=%q input=%q", runner.gotSessionID, runner.gotInput)
	}
}

func TestNewAgentHandler_RejectsEmptyPrompt(t *testing.T) {
	sessions := &fakeSessionProvider{sessionID: "sess-123"}
	runner := &fakeTurnExecutor{}

	h := NewAgentHandler(sessions, runner, "local", nil)
	err := h(context.Background(), store.Task{
		ID:      11,
		Kind:    store.TaskKindReminder,
		Payload: json.RawMessage(`{}`),
	})
	if err == nil {
		t.Fatal("expected error for empty prompt, got nil")
	}
}
