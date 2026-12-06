package store

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
)

// InsertMemory сохраняет воспоминание с его эмбеддингом и возвращает id записи.
func (s *Store) InsertMemory(ctx context.Context, m Memory, embedding []float64) (int64, error) {
	if len(embedding) == 0 {
		return 0, errors.New("embedding is required")
	}

	var id int64
	err := s.pool.QueryRow(ctx, `
		INSERT INTO memories (user_id, content, tags, embedding)
		VALUES ($1, $2, COALESCE($3::text[], '{}'), $4::vector)
		RETURNING id`,
		m.UserID, m.Content, m.Tags, encodeVector(embedding),
	).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("insert memory: %w", err)
	}
	return id, nil
}

// FindMemoryByContent возвращает воспоминание пользователя с точно таким же текстом.
func (s *Store) FindMemoryByContent(ctx context.Context, userID, content string) (Memory, error) {
	var m Memory
	err := s.pool.QueryRow(ctx, `
		SELECT id, user_id, content, COALESCE(tags, '{}'), created_at
		FROM memories
		WHERE user_id = $1 AND content = $2`,
		userID, content,
	).Scan(&m.ID, &m.UserID, &m.Content, &m.Tags, &m.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Memory{}, ErrNotFound
	}
	if err != nil {
		return Memory{}, fmt.Errorf("find memory by content: %w", err)
	}
	return m, nil
}

// SearchMemories возвращает не более limit воспоминаний пользователя, ближайших к embedding.
// В Score лежит косинусная близость (1 - дистанция), порядок - от самых близких.
func (s *Store) SearchMemories(ctx context.Context, userID string, embedding []float64, limit int) ([]Memory, error) {
	if limit <= 0 {
		limit = 5
	}

	rows, err := s.pool.Query(ctx, `
		SELECT id, user_id, content, COALESCE(tags, '{}'),
		       1 - (embedding <=> $1::vector) AS score, created_at
		FROM memories
		WHERE user_id = $2
		ORDER BY embedding <=> $1::vector, id
		LIMIT $3`,
		encodeVector(embedding), userID, limit,
	)
	if err != nil {
		return nil, fmt.Errorf("query memories: %w", err)
	}
	defer rows.Close()

	var memories []Memory
	for rows.Next() {
		var m Memory
		var score float64
		if err := rows.Scan(&m.ID, &m.UserID, &m.Content, &m.Tags, &score, &m.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan memory: %w", err)
		}
		m.Score = float32(score)
		memories = append(memories, m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate memories: %w", err)
	}
	return memories, nil
}

// encodeVector приводит вектор к текстовому виду "[0.1,0.2,...]", который принимает тип vector.
func encodeVector(vec []float64) string {
	var b strings.Builder
	b.WriteByte('[')
	for i, v := range vec {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(strconv.FormatFloat(v, 'f', -1, 64))
	}
	b.WriteByte(']')
	return b.String()
}
