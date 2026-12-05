package store

import (
	"context"
	"fmt"
)

func (s *Store) AppendMessage(ctx context.Context, m Message) (int64, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx)

	var id int64
	err = tx.QueryRow(ctx, `
		INSERT INTO messages (session_id, role, content, tool_calls, tool_call_id, tokens_estimate)
		VALUES ($1::uuid, $2, $3, $4::jsonb, NULLIF($5, ''), $6)
		RETURNING id`,
		m.SessionID, m.Role, m.Content, m.ToolCalls, m.ToolCallID, m.TokensEstimate,
	).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("insert message: %w", err)
	}

	if _, err := tx.Exec(ctx, `UPDATE sessions SET updated_at = NOW() WHERE id = $1::uuid`, m.SessionID); err != nil {
		return 0, fmt.Errorf("touch session: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("commit tx: %w", err)
	}
	return id, nil
}

func (s *Store) ListMessages(ctx context.Context, sessionID string, limit int) ([]Message, error) {
	if limit <= 0 {
		limit = 50
	}

	return s.queryMessages(ctx, `
		SELECT id, session_id::text, role, content,
		       COALESCE(tool_calls, 'null'::jsonb),
		       COALESCE(tool_call_id, ''),
		       tokens_estimate, created_at
		FROM (
			SELECT * FROM messages
			WHERE session_id = $1::uuid
			ORDER BY id DESC
			LIMIT $2
		) sub
		ORDER BY id ASC`, sessionID, limit)
}

// ListMessagesAfter возвращает все сообщения сессии с id больше afterMessageID, от старых к новым.
func (s *Store) ListMessagesAfter(ctx context.Context, sessionID string, afterMessageID int64) ([]Message, error) {
	return s.queryMessages(ctx, `
		SELECT id, session_id::text, role, content,
		       COALESCE(tool_calls, 'null'::jsonb),
		       COALESCE(tool_call_id, ''),
		       tokens_estimate, created_at
		FROM messages
		WHERE session_id = $1::uuid AND id > $2
		ORDER BY id ASC`, sessionID, afterMessageID)
}

func (s *Store) queryMessages(ctx context.Context, sql string, args ...any) ([]Message, error) {
	rows, err := s.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("query messages: %w", err)
	}
	defer rows.Close()

	var msgs []Message
	for rows.Next() {
		var m Message
		if err := rows.Scan(&m.ID, &m.SessionID, &m.Role, &m.Content,
			&m.ToolCalls, &m.ToolCallID, &m.TokensEstimate, &m.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan message: %w", err)
		}
		if string(m.ToolCalls) == "null" {
			m.ToolCalls = nil
		}
		msgs = append(msgs, m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate messages: %w", err)
	}
	return msgs, nil
}
