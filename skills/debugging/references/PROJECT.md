# Отладка проекта: команды и известные грабли

## Быстрый порядок

1. `git status --short` и `git log --oneline -10` — что менялось.
2. `docker compose ps` — какие сервисы живы.
3. `docker compose logs --tail=200` — ошибки по времени.
4. Воспроизведи точечной командой или тестом.
5. Читай код по стеку ошибки, а не весь репозиторий.

## Go

```bash
go build -mod=vendor ./...
go vet -mod=vendor ./...
go test -mod=vendor -count=1 ./internal/... ./cmd/...
go test -mod=vendor -count=1 -run TestName ./internal/tools/...
go test -mod=vendor -count=1 -v ./internal/agent/...
gofmt -l cmd internal
go mod verify
```

- `-count=1` отключает кеш тестов.
- `-race` добавляй, только если окружение поддерживает race detector; на Windows может понадобиться CGO и компилятор C.
- Не запускай все тесты на каждом шаге: сначала пакет или `-run`, в конце — общие проверки.
- Падение `go test` с таймаутом часто означает зависший контекст, сеть или мьютекс, а не медленный тест.

## Docker

```bash
docker compose ps
docker compose logs --tail=200
docker compose logs -f --tail=100 telegram-bot
docker compose up -d postgres litellm searxng
docker compose restart telegram-bot
docker compose build telegram-bot
```

Сервисы и порты:

| Сервис | Контейнер | Порт на хосте |
|---|---|---|
| PostgreSQL + pgvector | `assistant-postgres` | `5433` |
| LiteLLM | `assistant-litellm` | `4000`, UI `/ui` |
| SearXNG | `assistant-searxng` | `8888` |
| Jaeger | `assistant-jaeger` | `16686` |
| Telegram-бот | `assistant-telegram` | нет входящих портов |

Внутри docker-сети БД — `postgres:5432`, шлюз — `litellm:4000`. Значения `localhost` из `.env` внутри контейнера не работают. `telegram-bot` монтирует корень проекта в `/workspace`.

Не выполняй `docker compose down -v`, удаление volume и `docker system prune` без явного согласия: это уничтожит данные.

## Логи

Логи структурные, JSON (`slog`). Ищи уровни и поля:

```bash
docker compose logs --tail=300 telegram-bot
docker compose logs --tail=300 litellm
```

Windows PowerShell:

```powershell
docker compose logs --tail=300 telegram-bot | Select-String '"level":"ERROR"'
```

Linux/macOS:

```bash
docker compose logs --tail=300 telegram-bot | grep '"level":"ERROR"'
```

Полезные поля: `session_id`, `step`, `tool`, `tool_call_id`, `task_id`, `worker_id`, `attempt`, `err`, `total_tokens`.

## PostgreSQL

Пользователь и база по умолчанию — `assistant` и `assistant_db`; в контейнере есть переменные `POSTGRES_USER` и `POSTGRES_DB`.

```bash
docker compose exec -T postgres sh -lc 'psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -c "SELECT 1;"'
```

Read-only диагностика:

```sql
SELECT id, user_id, active_channel, summary_cutoff_message_id, updated_at
FROM sessions ORDER BY updated_at DESC LIMIT 10;

SELECT id, session_id, role, left(content, 120) AS preview, tool_call_id, created_at
FROM messages ORDER BY id DESC LIMIT 30;

SELECT id, kind, status, run_at, source_channel, session_id, left(payload::text, 120) AS payload
FROM tasks ORDER BY id DESC LIMIT 30;

SELECT id, user_id, left(content, 120) AS preview, created_at
FROM memories ORDER BY id DESC LIMIT 10;
```

Проверка размерности pgvector:

```sql
SELECT count(*) FROM memories WHERE embedding IS NULL;
```

`DELETE`, `UPDATE`, `DROP` и правку схемы выполняй только с согласия пользователя.

## LiteLLM и модели

```bash
docker compose logs --tail=300 litellm
```

Проверка здоровья (Windows использует настоящий curl через `curl.exe`):

```powershell
curl.exe -s http://localhost:4000/health
```

Linux/macOS:

```bash
curl -s http://localhost:4000/health
```

- UI и расход токенов: `http://localhost:4000/ui`.
- Трассировки: `http://localhost:16686`, сервис `assistant-litellm`.
- Модели и алиасы — `litellm_config.yaml` (`default-chat`, `fast-helper`, `default-embedding`).
- `LITELLM_MASTER_KEY` обязателен: без него `config.Load` завершится ошибкой.
- Ответ шлюза со статусом 4xx содержит тело с причиной; читай его, а не только код.
- `max_budget` и `budget_duration` ограничивают расход; при исчерпании бюджета запросы начнут падать.

## Telegram

- `docker compose logs -f --tail=100 telegram-bot`.
- `409 Conflict` на `getUpdates` означает установленный вебхук или второй запущенный экземпляр бота.
- Проверка вебхука без вывода токена:

```powershell
curl.exe -s "https://api.telegram.org/bot$env:TELEGRAM_BOT_TOKEN/getWebhookInfo"
```

```bash
curl -s "https://api.telegram.org/bot$TELEGRAM_BOT_TOKEN/getWebhookInfo"
```

Снять вебхук можно через `deleteWebhook`, но только по согласованию: это меняет состояние бота.

- `TELEGRAM_ALLOWED_USERS` — только числовые id, `@username` не подходит.
- Подтверждения ждут 5 минут, после чего действие отклоняется.
- Поллер напоминаний работает внутри процесса бота раз в 30 секунд.

## Worker и очередь задач

- `cmd/worker` запускает пул воркеров; при старте `RequeueRunningTasks` возвращает застрявшие `running` в очередь.
- `kind=reminder` воркер не исполняет: напоминания доставляет интерфейс-получатель.
- Смотри `tasks.status`, `run_at`, `payload` и логи с `task_id`/`attempt`.
- Ошибка handler'а ведёт к повтору или `failed`; повторный запуск задачи может дублировать побочный эффект.

## SearXNG и веб-инструменты

```powershell
curl.exe -s "http://localhost:8888/search?q=test&format=json"
```

```bash
curl -s "http://localhost:8888/search?q=test&format=json"
```

- `403` обычно значит, что в `searxng/settings.yml` не включён формат `json`.
- Пустой ответ или ошибка соединения — контейнер `searxng` не запущен.
- Адрес задаётся `SEARXNG_URL`.
- `fetch_url` блокирует локальные и приватные адреса (SSRF) — это ожидаемо, а не баг.

## Память и pgvector

- Размерность `EMBEDDING_DIMS` должна совпадать с `vector(1536)` в `init.sql` и `dimensions` в `litellm_config.yaml`.
- Ошибки recall не прерывают ход: в логах будет `memory recall failed`, ответ продолжится без воспоминаний.
- Проверь `MEMORY_ENABLED`, `MEMORY_MIN_SCORE`, `MEMORY_TOP_K`.
- Пустые или NULL-эмбеддинги не участвуют в поиске.

## Инструменты, shell и скиллы

- `run_command` возвращает `STATUS: ok`, `STATUS: exit error` или `STATUS: timed out`. Таймаут по умолчанию 15 секунд, максимум 300.
- В Docker-песочнице нет сети (`--network none`): `git fetch`, `go get`, `npm install` там не работают.
- Изменяющие инструменты требуют подтверждения; отказ пользователя — не ошибка транспорта, не повторяй вызов автоматически.
- Файловые инструменты не выходят за workspace; `.env` и ключи заблокированы.
- Невалидный `skills/<name>/SKILL.md` валит инициализацию реестра: проверь `load skills` в логах, имя скилла и каталог, YAML-шапку.
- На Windows это PowerShell: нет `&&`, `||` и POSIX-утилит; используй `;`, `Select-String` и `curl.exe`.

## Известные грабли

- `DATABASE_URL` или `LITELLM_URL` с `localhost` внутри контейнера — подключения не будет.
- Порт `5433` на хосте уже занят — контейнер `postgres` не стартует.
- `LITELLM_MASTER_KEY` не задан — приложение падает на старте.
- `agent loop exceeded max steps` — модель зациклилась на вызовах инструментов; смотри историю `messages`.
- `400` от шлюза из-за нарушения протокола tool calls — проверь `tool_calls` и `tool_call_id` в `messages`.
- После прерывания хода в истории может не хватать tool-результата; код чинит это через `repairToolResults`, но старые данные стоит проверить.
- Сжатие истории: если `summary_cutoff_message_id` указывает слишком далеко, модель теряет часть контекста.
- Флаг `SHELL_SANDBOX_IMAGE` пуст — команды идут в локальной оболочке, а не в изоляции.
