package store

import (
	"encoding/json"
	"time"
)

type Session struct {
	ID, UserID, ActiveChannel, Summary string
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
