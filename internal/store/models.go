package store

import (
	"encoding/json"
	"time"
)

const (
	TaskStatusPending = "pending"
	TaskStatusRunning = "running"
	TaskStatusDone    = "done"
	TaskStatusFailed  = "failed"

	TaskKindUserRequest   = "user_request"
	TaskKindReminder      = "reminder"
	TaskKindOSSAutonomous = "oss_autonomous"
)

type Session struct {
	ID, UserID, ActiveChannel, Summary string
	SummaryCutoffID                    int64 // id последнего сообщения, которое покрывает Summary; 0 - саммари нет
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
	ID        int64
	UserID    string
	Content   string
	Tags      []string
	Score     float32
	CreatedAt time.Time
}

type Task struct {
	ID            int64
	SessionID     string          // пустая строка, если задача не привязана к сессии
	SourceChannel string          // cli, telegram, scheduler и т.д.
	Kind          string          // user_request, reminder, oss_autonomous
	Payload       json.RawMessage // произвольный JSON с параметрами задачи
	Status        string          // pending, running, done, failed
	RunAt         time.Time
	CreatedAt     time.Time
}

type EnqueueTaskParams struct {
	SessionID     string
	SourceChannel string
	Kind          string
	Payload       json.RawMessage
	RunAt         time.Time // если zero - возьмётся текущее время в БД/коде
}
