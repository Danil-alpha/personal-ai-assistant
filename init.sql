CREATE DATABASE litellm_db;
CREATE EXTENSION IF NOT EXISTS vector;

-- Общие сессии между интерфейсами (CLI, Telegram и др.)
CREATE TABLE IF NOT EXISTS sessions (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id TEXT NOT NULL,
    active_channel TEXT NOT NULL,
    summary TEXT DEFAULT '',
    summary_cutoff_message_id BIGINT, -- саммари покрывает сообщения с id до этого включительно; NULL - саммари нет
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- Краткосрочная история сообщений в сессии
CREATE TABLE IF NOT EXISTS messages (
    id BIGSERIAL PRIMARY KEY,
    session_id UUID NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    role TEXT NOT NULL, -- system, user, assistant, tool
    content TEXT NOT NULL,
    tool_calls JSONB,
    tool_call_id TEXT,
    tokens_estimate INT DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- Долговременная память (факты + векторный поиск)
CREATE TABLE IF NOT EXISTS memories (
    id BIGSERIAL PRIMARY KEY,
    user_id TEXT NOT NULL,
    content TEXT NOT NULL,
    tags TEXT[] DEFAULT '{}',
    embedding vector(1536), -- совпадает с dimensions в litellm_config.yaml
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_memories_embedding
    ON memories USING ivfflat (embedding vector_cosine_ops) WITH (lists = 50);

-- Общая очередь задач и напоминаний
CREATE TABLE IF NOT EXISTS tasks (
    id BIGSERIAL PRIMARY KEY,
    session_id UUID REFERENCES sessions(id) ON DELETE SET NULL,
    source_channel TEXT NOT NULL,
    kind TEXT NOT NULL, -- user_request, reminder, oss_autonomous
    payload JSONB NOT NULL,
    status TEXT NOT NULL DEFAULT 'pending', -- pending, running, done, failed
    run_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);