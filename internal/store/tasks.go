package store

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
)

func (s *Store) EnqueueTask(ctx context.Context, p EnqueueTaskParams) (Task, error) {
	if p.SourceChannel == "" {
		p.SourceChannel = "worker"
	}
	if p.Kind == "" {
		p.Kind = TaskKindUserRequest
	}
	payload := p.Payload
	if len(payload) == 0 {
		payload = json.RawMessage(`{}`)
	}
	runAt := p.RunAt
	if runAt.IsZero() {
		runAt = time.Now().UTC()
	}

	var t Task
	err := s.pool.QueryRow(ctx, `
		INSERT INTO tasks (session_id, source_channel, kind, payload, status, run_at)
		VALUES (NULLIF($1, '')::uuid, $2, $3, $4::jsonb, $5, $6)
		RETURNING id, COALESCE(session_id::text, ''), source_channel, kind, payload, status, run_at, created_at`,
		p.SessionID, p.SourceChannel, p.Kind, payload, TaskStatusPending, runAt,
	).Scan(&t.ID, &t.SessionID, &t.SourceChannel, &t.Kind, &t.Payload, &t.Status, &t.RunAt, &t.CreatedAt)
	if err != nil {
		return Task{}, fmt.Errorf("enqueue task: %w", err)
	}
	return t, nil
}

// ClaimDueTasks атомарно забирает до limit готовых задач и переводит их в статус running.
func (s *Store) ClaimDueTasks(ctx context.Context, limit int) ([]Task, error) {
	if limit <= 0 {
		limit = 5
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin claim tx: %w", err)
	}
	defer tx.Rollback(ctx)

	rows, err := tx.Query(ctx, `
		WITH due AS (
			SELECT id
			FROM tasks
			-- Напоминания воркером не исполняются: их доставляют интерфейсы (internal/reminders).
			WHERE status = $1 AND run_at <= NOW() AND kind <> 'reminder'
			ORDER BY run_at ASC, id ASC
			LIMIT $2
			FOR UPDATE SKIP LOCKED
		)
		UPDATE tasks AS t
		SET status = $3
		FROM due
		WHERE t.id = due.id
		RETURNING t.id, COALESCE(t.session_id::text, ''), t.source_channel, t.kind, t.payload, t.status, t.run_at, t.created_at`,
		TaskStatusPending, limit, TaskStatusRunning,
	)
	if err != nil {
		return nil, fmt.Errorf("claim due tasks: %w", err)
	}
	defer rows.Close()

	var claimed []Task
	for rows.Next() {
		var t Task
		if err := rows.Scan(&t.ID, &t.SessionID, &t.SourceChannel, &t.Kind, &t.Payload, &t.Status, &t.RunAt, &t.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan claimed task: %w", err)
		}
		claimed = append(claimed, t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate claimed tasks: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit claim tx: %w", err)
	}
	return claimed, nil
}

func (s *Store) MarkTaskDone(ctx context.Context, taskID int64) error {
	ct, err := s.pool.Exec(ctx, `
		UPDATE tasks
		SET status = $2
		WHERE id = $1`,
		taskID, TaskStatusDone,
	)
	if err != nil {
		return fmt.Errorf("mark task %d done: %w", taskID, err)
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) MarkTaskFailed(ctx context.Context, taskID int64) error {
	ct, err := s.pool.Exec(ctx, `
		UPDATE tasks
		SET status = $2
		WHERE id = $1`,
		taskID, TaskStatusFailed,
	)
	if err != nil {
		return fmt.Errorf("mark task %d failed: %w", taskID, err)
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) RequeueRunningTasks(ctx context.Context) (int64, error) {
	ct, err := s.pool.Exec(ctx, `
		UPDATE tasks
		SET status = $1
		WHERE status = $2`,
		TaskStatusPending, TaskStatusRunning,
	)
	if err != nil {
		return 0, fmt.Errorf("requeue running tasks: %w", err)
	}
	return ct.RowsAffected(), nil
}

func (s *Store) RescheduleTask(ctx context.Context, taskID int64, runAt time.Time) error {
	if runAt.IsZero() {
		runAt = time.Now().UTC().Add(5 * time.Second)
	}
	ct, err := s.pool.Exec(ctx, `
		UPDATE tasks
		SET status = $2, run_at = $3
		WHERE id = $1`,
		taskID, TaskStatusPending, runAt,
	)
	if err != nil {
		return fmt.Errorf("reschedule task %d: %w", taskID, err)
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ClaimDueReminders атомарно забирает до limit дозревших напоминаний канала и переводит
// их в статус running. Доставку выполняет процесс интерфейса (Telegram-бот, CLI),
// а не фоновый воркер - см. internal/reminders.
func (s *Store) ClaimDueReminders(ctx context.Context, sourceChannel string, limit int) ([]Task, error) {
	if limit <= 0 {
		limit = 10
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin claim tx: %w", err)
	}
	defer tx.Rollback(ctx)

	rows, err := tx.Query(ctx, `
		WITH due AS (
			SELECT id
			FROM tasks
			WHERE status = $1 AND kind = $2 AND source_channel = $3 AND run_at <= NOW()
			ORDER BY run_at ASC, id ASC
			LIMIT $4
			FOR UPDATE SKIP LOCKED
		)
		UPDATE tasks AS t
		SET status = $5
		FROM due
		WHERE t.id = due.id
		RETURNING t.id, COALESCE(t.session_id::text, ''), t.source_channel, t.kind, t.payload, t.status, t.run_at, t.created_at`,
		TaskStatusPending, TaskKindReminder, sourceChannel, limit, TaskStatusRunning,
	)
	if err != nil {
		return nil, fmt.Errorf("claim due reminders: %w", err)
	}
	defer rows.Close()

	var claimed []Task
	for rows.Next() {
		var t Task
		if err := rows.Scan(&t.ID, &t.SessionID, &t.SourceChannel, &t.Kind, &t.Payload, &t.Status, &t.RunAt, &t.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan claimed reminder: %w", err)
		}
		claimed = append(claimed, t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate claimed reminders: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit claim tx: %w", err)
	}
	return claimed, nil
}

// ListDueReminders возвращает дозревшие неисполненные напоминания канала, не меняя их статус.
// CLI показывает их при запуске и помечает выполненными через MarkTaskDone.
func (s *Store) ListDueReminders(ctx context.Context, sourceChannel string) ([]Task, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, COALESCE(session_id::text, ''), source_channel, kind, payload, status, run_at, created_at
		FROM tasks
		WHERE status = $1 AND kind = $2 AND source_channel = $3 AND run_at <= NOW()
		ORDER BY run_at ASC, id ASC`,
		TaskStatusPending, TaskKindReminder, sourceChannel,
	)
	if err != nil {
		return nil, fmt.Errorf("list due reminders: %w", err)
	}
	defer rows.Close()

	var tasks []Task
	for rows.Next() {
		var t Task
		if err := rows.Scan(&t.ID, &t.SessionID, &t.SourceChannel, &t.Kind, &t.Payload, &t.Status, &t.RunAt, &t.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan reminder: %w", err)
		}
		tasks = append(tasks, t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate reminders: %w", err)
	}
	return tasks, nil
}
