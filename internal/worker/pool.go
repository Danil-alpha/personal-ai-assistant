package worker

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"personal-ai-assistant/internal/store"
)

type HandlerFunc func(ctx context.Context, task store.Task) error

type QueueStore interface {
	ClaimDueTasks(ctx context.Context, limit int) ([]store.Task, error)
	MarkTaskDone(ctx context.Context, taskID int64) error
	MarkTaskFailed(ctx context.Context, taskID int64) error
	RequeueRunningTasks(ctx context.Context) (int64, error)
	RescheduleTask(ctx context.Context, taskID int64, runAt time.Time) error
}

type Config struct {
	Workers      int
	BatchSize    int
	PollInterval time.Duration
	TaskTimeout  time.Duration
	MaxRetries   int
	RetryDelay   time.Duration
}

func (c Config) withDefaults() Config {
	if c.Workers <= 0 {
		c.Workers = 3
	}
	if c.BatchSize <= 0 {
		c.BatchSize = 6
	}
	if c.PollInterval <= 0 {
		c.PollInterval = 2 * time.Second
	}
	if c.TaskTimeout <= 0 {
		c.TaskTimeout = 2 * time.Minute
	}
	if c.MaxRetries < 0 {
		c.MaxRetries = 0
	}
	if c.RetryDelay <= 0 {
		c.RetryDelay = 5 * time.Second
	}
	return c
}

type Pool struct {
	cfg      Config
	store    QueueStore
	handler  HandlerFunc
	logger   *slog.Logger
	attempts map[int64]int
	mu       sync.Mutex
}

func NewPool(cfg Config, st QueueStore, handler HandlerFunc, logger *slog.Logger) *Pool {
	if logger == nil {
		logger = slog.Default()
	}
	return &Pool{
		cfg:      cfg.withDefaults(),
		store:    st,
		handler:  handler,
		logger:   logger,
		attempts: make(map[int64]int),
	}
}

func (p *Pool) Run(ctx context.Context) {
	if recovered, err := p.store.RequeueRunningTasks(ctx); err != nil {
		if ctx.Err() == nil {
			p.logger.Warn("failed to requeue running tasks on startup", "err", err)
		}
	} else if recovered > 0 {
		p.logger.Info("requeued stale running tasks on startup", "count", recovered)
	}

	jobs := make(chan store.Task, p.cfg.Workers*2)
	var wg sync.WaitGroup

	for i := 0; i < p.cfg.Workers; i++ {
		wg.Add(1)
		go func(workerID int) {
			defer wg.Done()
			for task := range jobs {
				p.runOne(ctx, workerID, task)
			}
		}(i + 1)
	}

	ticker := time.NewTicker(p.cfg.PollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			close(jobs)
			wg.Wait()
			return
		case <-ticker.C:
			p.pollOnce(ctx, jobs)
		}
	}
}

func (p *Pool) pollOnce(ctx context.Context, jobs chan<- store.Task) {
	if ctx.Err() != nil {
		return
	}
	tasks, err := p.store.ClaimDueTasks(ctx, p.cfg.BatchSize)
	if err != nil {
		if ctx.Err() == nil {
			p.logger.Error("claim due tasks failed", "err", err)
		}
		return
	}
	for _, t := range tasks {
		select {
		case <-ctx.Done():
			return
		case jobs <- t:
		}
	}
}

func (p *Pool) nextAttempt(taskID int64) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.attempts[taskID]++
	return p.attempts[taskID]
}

func (p *Pool) clearAttempt(taskID int64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.attempts, taskID)
}

func (p *Pool) runOne(parentCtx context.Context, workerID int, task store.Task) {
	taskCtx, cancel := context.WithTimeout(parentCtx, p.cfg.TaskTimeout)
	defer cancel()

	attempt := p.nextAttempt(task.ID)

	p.logger.Info("worker starting task",
		"worker_id", workerID,
		"task_id", task.ID,
		"kind", task.Kind,
		"session_id", task.SessionID,
		"attempt", attempt,
	)

	if p.handler == nil {
		p.clearAttempt(task.ID)
		_ = p.store.MarkTaskFailed(context.Background(), task.ID)
		return
	}

	if err := p.handler(taskCtx, task); err != nil {
		if attempt <= p.cfg.MaxRetries && parentCtx.Err() == nil {
			nextRun := time.Now().UTC().Add(p.cfg.RetryDelay)
			p.logger.Warn("task failed, scheduling retry",
				"worker_id", workerID,
				"task_id", task.ID,
				"attempt", attempt,
				"max_retries", p.cfg.MaxRetries,
				"next_run_at", nextRun,
				"err", err,
			)
			if reschedErr := p.store.RescheduleTask(context.Background(), task.ID, nextRun); reschedErr == nil {
				return
			}
		}

		p.clearAttempt(task.ID)
		p.logger.Error("task failed",
			"worker_id", workerID,
			"task_id", task.ID,
			"attempt", attempt,
			"err", err,
		)
		_ = p.store.MarkTaskFailed(context.Background(), task.ID)
		return
	}

	p.clearAttempt(task.ID)
	if err := p.store.MarkTaskDone(context.Background(), task.ID); err != nil {
		p.logger.Error("mark task done failed",
			"worker_id", workerID,
			"task_id", task.ID,
			"err", err,
		)
		return
	}

	p.logger.Info("worker completed task",
		"worker_id", workerID,
		"task_id", task.ID,
		"attempt", attempt,
	)
}
