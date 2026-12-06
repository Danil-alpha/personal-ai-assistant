# AGENTS.md

## Проект
Персональный AI-ассистент разработчика на Go с PostgreSQL (`pgvector`) и шлюзом LiteLLM (модели через DeepSeek).

## Ключевые компоненты
- `cmd/cli`: точка входа CLI (многоходовой REPL, подтверждения y/a/n в терминале), работа с сессиями и запуск `agent.Runner`.
- `cmd/telegram` + `internal/telegram`: Telegram-интерфейс на long polling. Клиент Bot API (`client.go`), агентная логика бота (`bot.go`), подтверждения инлайн-кнопками (`approver.go`). `cmd/telegram/main.go` собирает store, реестр инструментов, память, `agent.Runner` и `telegram.Bot`.
- `cmd/worker`: фоновый воркер для очереди `tasks` (пул исполнителей, таймауты, восстановление застрявших задач после рестарта).
- `internal/agent`: ядро Agent Loop, сборка контекста и сжатие истории сессии в `sessions.summary` (граница покрытия - `summary_cutoff_message_id`).
- `internal/tools`: единый контракт и реестр инструментов, файловые инструменты и безопасная работа с workspace.
- `internal/tools/skills` + `skills/`: стандарт SKILL.md (Agent Skills) - каталог `skills/<имя>/SKILL.md` с YAML-шапкой (name, description), валидацией и прогрессивной загрузкой через инструмент `load_skill`.
- `skills/git-workflow`: локальный Git через `run_command` - статус, diff, история, ветки, коммиты, merge/rebase и конфликты; никаких force/reset/clean без явной просьбы пользователя.
- `skills/code-review`: ревью изменений и GitHub PR - уровни важности, Go-чек-лист (`references/GO-CHECKLIST.md`), формат находок `path:line` с влиянием и исправлением; код не правится без просьбы.
- `skills/debugging`: систематическая отладка - воспроизведение, гипотезы, минимальные правки и проверка; проектные команды, логи, SQL и известные грабли в `references/PROJECT.md`.
- `internal/tools/web`: `web_search` и `fetch_url` через локальный SearXNG (`SEARXNG_URL`), SSRF-защита: приватные и локальные адреса блокируются на уровне DNS и соединения.
- `internal/tools/github` + `skills/github`: GitHub REST API - `github_read` (GET, без подтверждения) и `github_write` (POST/PATCH/PUT/DELETE, подтверждение обязательно), токен `GITHUB_TOKEN`, адрес API `GITHUB_API_URL`; скилл содержит порядок работы и шпаргалку по эндпоинтам.
- `internal/tools/sandbox` + `internal/tools/shell.go`: резолвинг путей внутри workspace, блок-лист секретов, shell-инструмент `run_command` с опциональным запуском в docker-песочнице (`SHELL_SANDBOX_IMAGE`).
- `internal/store`: доступ к PostgreSQL (`sessions`, `messages`, `memories`, `tasks`).
- `internal/memory`: долговременные воспоминания - эмбеддинги, поиск через pgvector, подмешивание контекста в ход и инструмент `save_memory`. Инструменты, зависящие от доменного сервиса, живут рядом с сервисом, а не в `internal/tools`; в реестр их регистрирует точка входа (`cmd/cli/main.go`, `cmd/telegram/main.go`).
- `internal/reminders`: напоминания по расписанию - инструмент `create_reminder` пишет в очередь `tasks` (kind `reminder`), доставку выполняет поллер в процессе интерфейса-получателя: Telegram-бот шлёт сообщение в чат, CLI показывает просроченные при запуске и между ходами. Фоновый `cmd/worker` напоминания не исполняет (`ClaimDueTasks` их исключает).
- `internal/gateway`: клиент к LiteLLM (`/v1/chat/completions`, `/v1/embeddings`) - единая точка всех вызовов моделей.
- `internal/mcp`: stdio-клиент MCP-серверов (переменные `MCP_SERVER_*`); инструменты внешнего сервера попадают в общий реестр.

## Запуск и окружение
- `docker-compose.yml` поднимает `postgres` (`pgvector/pgvector:pg16`, хост-порт `5433`), `litellm` (порт `4000`), `searxng` (локальный метапоиск без API-ключей, порт `8888`), `jaeger` (приём OTLP-трейсов, UI `http://localhost:16686`) и `telegram-bot` (собирается из корневого `Dockerfile`).
- Внутри docker-сети `DATABASE_URL` и `LITELLM_URL` переопределяются на имена сервисов (`postgres:5432`, `litellm:4000`); значения `localhost` из `.env` внутри контейнера не работают.
- Корневой `Dockerfile` собирает `assistant-telegram` и `assistant-cli` из `vendor/`; `Dockerfile.sandbox` - отдельный образ для shell-изоляции (`docker build -f Dockerfile.sandbox -t assistant-sandbox:latest .`).
- `.dockerignore` исключает `.env*`, кеши и артефакты сборки; `.env.example` - единственный env-файл, попадающий в контекст.
- Наблюдаемость: структурированные JSON-логи (slog); трейсы вызовов моделей LiteLLM → Jaeger (сервис `assistant-litellm`); расход токенов - LiteLLM UI `http://localhost:4000/ui`; бюджет шлюза - `litellm_settings.max_budget` в `litellm_config.yaml`.
- Валидация: `go build -mod=vendor ./...`, `go vet -mod=vendor ./...`, `go test -mod=vendor ./internal/... ./cmd/...`, `gofmt -l cmd internal`.

## Поведение Telegram-бота
- Доступ: `TELEGRAM_ALLOWED_USERS` - только числовые id (`chat.id` или `from.id`), `@username` не поддерживается; пустой список = доступ всем. Отказ сопровождается сообщением с chat id пользователя.
- Сессии: отдельная сессия на чат, `active_channel = "telegram"`, `HistoryLimit = 50`; `/new` создаёт новую сессию, `/status` показывает текущую, `/start` и `/help` - справку.
- Память: `memoryUserID` привязывает воспоминания к первому id из белого списка, иначе к `"telegram"` - воспоминания общие для всех чатов.
- Напоминания: поллер внутри процесса бота раз в 30 с забирает дозревшие `tasks` (kind `reminder`, канал `telegram`) и шлёт их в чат; при опоздании добавляется пометка, при сбоях доставка повторяется до суток, задачи без chat id помечаются failed. Инструмент `create_reminder` получает сессию и chat id из контекста хода (`reminders.SessionContext`).
- Подтверждения: `write_file`, `edit_file`, `run_command` спрашивают разрешение инлайн-кнопками, таймаут 5 минут (`defaultApprovalTimeout`), после чего отказ; повторные нажатия и чужие callback-запросы игнорируются.
- Формат: ответы без Markdown, обычным текстом; длинные ответы разбиваются на части, клавиатура - на последней части.
- Транспорт: long polling, входящие порты не нужны; при установленном вебхуке `getUpdates` вернёт 409, вебхук надо снять.

## Правила работы
- Отвечай кратко, по делу и на русском языке, если не задан другой.
- Перед изменением или объяснением кода опирайся на фактические файлы репозитория и результаты инструментов.
- Никогда не читай и не выводи содержимое `.env` и секретов/ключей.
- Не выходи за пределы рабочей директории проекта при работе с файлами.

## После правок
- Если `edit_file` вернул ошибку (`old_text not found`, `occurs N times`) - сначала перечитай нужный фрагмент через `read_file`, потом повторяй правку. Не угадывай текст по памяти.
- После `write_file`/`edit_file` перечитай изменённый участок и убедись, что результат соответствует задуманному.
- Если `run_command` вернул `STATUS: timed out` или `STATUS: exit error`, считай это неудачей: не строй дальнейшие выводы на пустом выводе.
- Не утверждай, что код собирается или тесты проходят, если не видел вывода инструментов.
