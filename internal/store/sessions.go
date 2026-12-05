package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
)

func (s *Store) CreateSession(ctx context.Context, userID, channel string) (Session, error) {
	var sess Session
	err := s.pool.QueryRow(ctx, `
		INSERT INTO sessions (user_id, active_channel)
		VALUES ($1, $2)
		RETURNING id::text, user_id, active_channel, summary, COALESCE(summary_cutoff_message_id, 0), created_at, updated_at`,
		userID, channel,
	).Scan(&sess.ID, &sess.UserID, &sess.ActiveChannel, &sess.Summary, &sess.SummaryCutoffID, &sess.CreatedAt, &sess.UpdatedAt)
	if err != nil {
		return Session{}, fmt.Errorf("create session: %w", err)
	}
	return sess, nil
}

func (s *Store) GetSession(ctx context.Context, id string) (Session, error) {
	var sess Session
	err := s.pool.QueryRow(ctx, `
		SELECT id::text, user_id, active_channel, summary, COALESCE(summary_cutoff_message_id, 0), created_at, updated_at
		FROM sessions WHERE id = $1::uuid`, id,
	).Scan(&sess.ID, &sess.UserID, &sess.ActiveChannel, &sess.Summary, &sess.SummaryCutoffID, &sess.CreatedAt, &sess.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Session{}, ErrNotFound
	}
	if err != nil {
		return Session{}, fmt.Errorf("get session: %w", err)
	}
	return sess, nil
}

func (s *Store) FindLatestSession(ctx context.Context, userID, channel string) (Session, error) {
	var sess Session
	err := s.pool.QueryRow(ctx, `
	SELECT id::text, user_id, active_channel, summary, COALESCE(summary_cutoff_message_id, 0), created_at, updated_at
	FROM sessions
	WHERE user_id = $1 AND active_channel = $2
	ORDER BY updated_at DESC
	LIMIT 1`, userID, channel,
	).Scan(&sess.ID, &sess.UserID, &sess.ActiveChannel, &sess.Summary, &sess.SummaryCutoffID, &sess.CreatedAt, &sess.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Session{}, ErrNotFound
	}
	if err != nil {
		return Session{}, fmt.Errorf("find latest session: %w", err)
	}
	return sess, nil
}

func (s *Store) GetOrCreateSession(ctx context.Context, userID, channel string) (Session, error) {
	sess, err := s.FindLatestSession(ctx, userID, channel)
	if err == nil {
		return sess, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return Session{}, err
	}
	return s.CreateSession(ctx, userID, channel)
}

// UpdateSessionSummary сохраняет саммари и id последнего сообщения, которое оно покрывает.
func (s *Store) UpdateSessionSummary(ctx context.Context, sessionID, summary string, cutoffMessageID int64) error {
	tag, err := s.pool.Exec(ctx, `
		UPDATE sessions
		SET summary = $2, summary_cutoff_message_id = $3, updated_at = NOW()
		WHERE id = $1::uuid`,
		sessionID, summary, cutoffMessageID)
	if err != nil {
		return fmt.Errorf("update session summary: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
