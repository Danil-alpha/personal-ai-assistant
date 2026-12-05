package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"personal-ai-assistant/internal/agent-tools"
	"personal-ai-assistant/internal/store"
)

type TurnExecutor interface {
	RunTurn(ctx context.Context, sessionID, userInput string) (agent.TurnResult, error)
}

type SessionProvider interface {
	GetOrCreateSession(ctx context.Context, userID, channel string) (store.Session, error)
}

type taskPayload struct {
	Prompt      string `json:"prompt"`
	Message     string `json:"message"`
	Instruction string `json:"instruction"`
	Repo        string `json:"repo"`
	UserID      string `json:"user_id"`
}

func (p taskPayload) extractPrompt() string {
	for _, candidate := range []string{p.Prompt, p.Message, p.Instruction} {
		if trimmed := strings.TrimSpace(candidate); trimmed != "" {
			return trimmed
		}
	}
	if strings.TrimSpace(p.Repo) != "" {
		return fmt.Sprintf("Проанализируй репозиторий %s и подготовь краткий отчёт о текущем состоянии и задачах.", strings.TrimSpace(p.Repo))
	}
	return ""
}

// NewAgentHandler создаёт обработчик задач очереди, который исполняет их через agent.Runner.
func NewAgentHandler(sessions SessionProvider, runner TurnExecutor, defaultUserID string, logger *slog.Logger) HandlerFunc {
	if logger == nil {
		logger = slog.Default()
	}
	if strings.TrimSpace(defaultUserID) == "" {
		defaultUserID = "local"
	}

	return func(ctx context.Context, task store.Task) error {
		if runner == nil {
			return errors.New("turn executor is nil")
		}
		if sessions == nil {
			return errors.New("session provider is nil")
		}

		var payload taskPayload
		if len(task.Payload) > 0 {
			if err := json.Unmarshal(task.Payload, &payload); err != nil {
				return fmt.Errorf("decode task %d payload: %w", task.ID, err)
			}
		}

		prompt := payload.extractPrompt()
		if prompt == "" {
			switch task.Kind {
			case store.TaskKindUserRequest, store.TaskKindReminder, store.TaskKindOSSAutonomous:
				return fmt.Errorf("task %d (%s) has empty prompt", task.ID, task.Kind)
			default:
				return fmt.Errorf("unsupported task kind %q for task %d", task.Kind, task.ID)
			}
		}

		sessionID := strings.TrimSpace(task.SessionID)
		if sessionID == "" {
			userID := strings.TrimSpace(payload.UserID)
			if userID == "" {
				userID = defaultUserID
			}
			channel := strings.TrimSpace(task.SourceChannel)
			if channel == "" {
				channel = "worker"
			}
			sess, err := sessions.GetOrCreateSession(ctx, userID, channel)
			if err != nil {
				return fmt.Errorf("resolve session for task %d: %w", task.ID, err)
			}
			sessionID = sess.ID
		}

		res, err := runner.RunTurn(ctx, sessionID, prompt)
		if err != nil {
			return fmt.Errorf("run turn for task %d: %w", task.ID, err)
		}

		logger.Info("task prompt executed",
			"task_id", task.ID,
			"kind", task.Kind,
			"session_id", sessionID,
			"steps", res.Steps,
		)
		return nil
	}
}
