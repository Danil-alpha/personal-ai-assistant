package store

import (
	"encoding/json"
	"time"
)

type Session struct {
	ID, UserID, ActiveChannel, Summary string
	SummaryCutoffID                    int64 // id последнего сообщения, которое покрывает Summary; 0 — саммари нет
	CreatedAt, UpdatedAt               time.Time
}
type Message struct {
	ID                       int64
	SessionID, Role, Content string
	ToolCalls                json.RawMessage // nil если SQL NULL
	ToolCallID               string
	TokensEstimate           int
	CreatedAt                time.Time
}
type Memory struct {
	ID              int64
	UserID, Content string
	Tags            []string
	Score           float32
	CreatedAt       time.Time
}
