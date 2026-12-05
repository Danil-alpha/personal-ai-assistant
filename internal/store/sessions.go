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
		RETURNING id::text, user_id, active_channel, summary, created_at, updated_at`,
		userID, channel,
	).Scan(&sess.ID, &sess.UserID, &sess.ActiveChannel, &sess.Summary, &sess.CreatedAt, &sess.UpdatedAt)
	if err != nil {
		return Session{}, fmt.Errorf("create session: %w", err)
	}
	return sess, nil
}

func (s *Store) GetSession(ctx context.Context, id string) (Session, error) {
	var sess Session
	err := s.pool.QueryRow(ctx, `
		SELECT id::text, user_id, active_channel, summary, created_at, updated_at
		FROM sessions WHERE id = $1::uuid`, id,
	).Scan(&sess.ID, &sess.UserID, &sess.ActiveChannel, &sess.Summary, &sess.CreatedAt, &sess.UpdatedAt)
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
		SELECT id::text, user_id, active_channel, summary, created_at, updated_at
		FROM sessions
		WHERE user_id = $1 AND active_channel = $2
		ORDER BY updated_at DESC
		LIMIT 1`, userID, channel,
	).Scan(&sess.ID, &sess.UserID, &sess.ActiveChannel, &sess.Summary, &sess.CreatedAt, &sess.UpdatedAt)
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
