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
			WHERE status = $1 AND run_at <= NOW()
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
