# Personal-ai-assistant

Персональный AI-ассистент разработчика: самодельный Agent Loop на Go с нативным tool calling (без агентных библиотек), PostgreSQL с `pgvector` для долговременной памяти и шлюз LiteLLM (модели DeepSeek, эмбеддинги Gemini) как единая точка доступа к LLM.

Интерфейсы: CLI (`cmd/cli`), Telegram-бот (`cmd/telegram`), фоновый воркер (`cmd/worker`). Все интерфейсы разделяют одну базу данных - сессии, история и память общие: начатое в Telegram можно продолжить в CLI.

## Возможности

- **Агентный цикл** с нативным tool calling и ограничением числа шагов (`internal/agent`).
- **Файловые инструменты** в пределах workspace: чтение, запись, правка по уникальному фрагменту, поиск, листинг (`internal/tools/filetools`).
- **Иерархическое чтение структуры каталогов**: инструмент `tree` с настраиваемой глубиной (до 6 уровней).
- **Стандарт AGENTS.md**: инструкции собираются иерархически от корня репозитория к каталогу файла, агент может догрузить их инструментом `load_instructions`.
- **Стандарт SKILL.md** (спецификация Agent Skills): каталог `skills/<имя>/SKILL.md` с YAML-шапкой (name, description, compatibility), валидацией и прогрессивной загрузкой через `load_skill` (`internal/tools/skills`).
- **Shell-инструмент `run_command`** с подтверждением перед выполнением: опциональная изоляция в docker-песочнице, кроссплатформенность (PowerShell 7+ на Windows с fallback на 5.1, `sh` на Linux/macOS), таймаут до 300 с.
- **Веб-поиск без API-ключей**: инструменты `web_search` и `fetch_url` через локальный SearXNG (`internal/tools/web`); SSRF-защита - приватные и локальные адреса блокируются на уровне DNS и соединения.
- **Интеграция с GitHub**: инструменты `github_read` и `github_write` для GitHub REST API (`internal/tools/github`), скилл `skills/github`; чтение без подтверждения, изменения - с подтверждением и токеном `GITHUB_TOKEN`.
- **Скилл Git-workflow**: `skills/git-workflow` - работа с локальным репозиторием через `run_command`: статус, diff, история, ветки, коммиты, merge/rebase и разрешение конфликтов.
- **Скилл Code-review**: `skills/code-review` - ревью локальных изменений и GitHub PR с уровнями важности, Go-чек-листом и форматом находок `file:line`.
- **Скилл Debugging**: `skills/debugging` - систематическая отладка кода, тестов, Docker, Telegram, воркера и LiteLLM; проектные команды и известные грабли - в `references/PROJECT.md`.
- **Подключение MCP-серверов** по stdio: инструменты внешнего сервера попадают в общий реестр (`internal/mcp`).
- **Долговременная память**: факты сохраняются с эмбеддингами и подмешиваются в контекст через pgvector (`internal/memory`).
- **Сжатие истории (compaction)**: старая часть сессии пересказывается в `sessions.summary`, граница покрытия - `summary_cutoff_message_id`.
- **Telegram-бот**: long polling, белый список по числовым user id, подтверждение опасных действий инлайн-кнопками, сессии на чат.
- **Напоминания по расписанию**: инструмент `create_reminder` кладёт задачу в очередь `tasks`, Telegram-бот доставляет напоминание в чат в назначенное время (поллер внутри процесса бота), CLI показывает просроченные при запуске (`internal/reminders`).

## Наблюдаемость

- Структурированные JSON-логи (slog) во всех компонентах.
- Трассировка вызовов моделей: LiteLLM экспортирует span'ы по OTLP в Jaeger - UI на http://localhost:16686, сервис `assistant-litellm`.
- Дашборд расхода и учёт токенов: LiteLLM UI на http://localhost:4000/ui (вход - `LITELLM_MASTER_KEY`).
- Бюджет шлюза: `max_budget` в `litellm_config.yaml` (по умолчанию 100 $ на 30 дней).

## Структура

```
cmd/cli            - CLI-интерфейс (REPL)
cmd/telegram       - Telegram-бот
cmd/worker         - фоновый воркер очереди tasks
internal/agent     - ядро: цикл, контекст, подтверждения, сжатие истории
internal/tools     - реестр инструментов: файловые, shell, skills, web, GitHub, instructions
internal/memory    - долговременная память (pgvector)
internal/store     - доступ к PostgreSQL (sessions, messages, memories, tasks)
internal/gateway   - клиент LiteLLM: единая точка всех вызовов моделей
internal/telegram  - клиент Bot API и логика бота
internal/mcp       - stdio-клиент MCP-серверов
skills/            - каталог скиллов (SKILL.md + материалы)
searxng/           - конфигурация локального метапоиска
```

## Требования

- Docker и Docker Compose (БД, шлюз, метапоиск, трассировка, бот).
- Go 1.26+ - только для локального запуска без контейнеров.
- Ключи: `DEEPSEEK_API_KEY`, `GEMINI_API_KEY` (эмбеддинги), `LITELLM_MASTER_KEY`, `TELEGRAM_BOT_TOKEN` (для бота).

## Переменные окружения

Значения читаются из `.env` (`internal/config/config.go`). См. `.env.example`.

| Переменная | Обязательна | Назначение |
|---|---|---|
| `DATABASE_URL` | да | Подключение к PostgreSQL |
| `LITELLM_MASTER_KEY` | да | Ключ шлюза; без него `config.Load` падает |
| `LITELLM_URL` | нет | Адрес шлюза, по умолчанию `http://localhost:4000` |
| `DEFAULT_MODEL` | нет | Основная модель, по умолчанию `default-chat` |
| `MAX_AGENT_STEPS` | нет | Максимум шагов модели за ход, по умолчанию `12`; включает последовательные tool calls |
| `FAST_MODEL` | нет | Вспомогательная модель, по умолчанию `fast-helper` |
| `EMBEDDING_MODEL` | нет | Модель эмбеддингов, по умолчанию `default-embedding` |
| `EMBEDDING_DIMS` | нет | Размерность вектора, по умолчанию `1536` |
| `MEMORY_ENABLED` | нет | Включить память (по умолчанию `true`) |
| `MEMORY_TOP_K` | нет | Сколько воспоминаний подмешивать (по умолчанию `5`) |
| `MEMORY_MIN_SCORE` | нет | Порог косинусной близости (по умолчанию `0.5`) |
| `MEMORY_MAX_CHARS` | нет | Лимит длины факта (по умолчанию `500`) |
| `SUMMARY_ENABLED` | нет | Включить сжатие истории (по умолчанию `true`) |
| `SUMMARY_AFTER_MESSAGES` | нет | Сжимать после N сообщений (по умолчанию `30`) |
| `SUMMARY_KEEP_RECENT` | нет | Сколько последних сообщений не сжимать (по умолчанию `10`) |
| `SUMMARY_MAX_CHARS` | нет | Лимит длины саммари (по умолчанию `2000`) |
| `SHELL_TIMEOUT_SEC` | нет | Таймаут shell-команды (по умолчанию `15`) |
| `SHELL_SANDBOX_IMAGE` | нет | Образ песочницы; пусто - локальная оболочка |
| `SEARXNG_URL` | нет | Адрес SearXNG, по умолчанию `http://localhost:8888` |
| `GITHUB_TOKEN` | нет | Personal access token для GitHub API; нужен для приватных репозиториев и изменений |
| `GITHUB_API_URL` | нет | Адрес GitHub API, по умолчанию `https://api.github.com` |
| `TELEGRAM_BOT_TOKEN` | для бота | Токен от @BotFather |
| `TELEGRAM_ALLOWED_USERS` | нет | Числовые user/chat id через запятую; пусто - доступ всем |
| `MCP_SERVER_COMMAND` | нет | Команда запуска MCP-сервера |
| `MCP_SERVER_ARGS` | нет | Аргументы MCP-сервера |
| `MCP_SERVER_NAME` | нет | Имя MCP-сервера (по умолчанию `default`) |

## Запуск в Docker

```bash
cp .env.example .env      # заполнить ключи
docker compose up -d --build
docker compose logs -f telegram-bot
```

Поднимаются пять сервисов:

- `postgres` - `pgvector/pgvector:pg16`, порт хоста `5433`, схема из `init.sql` применяется при первом старте;
- `litellm` - шлюз на порту `4000`, конфигурация в `litellm_config.yaml`;
- `searxng` - локальный метапоиск без API-ключей, порт `8888`, конфигурация в `searxng/settings.yml`;
- `jaeger` - приём OTLP-трейсов от шлюза, UI на `http://localhost:16686`;
- `telegram-bot` - собранный из корневого `Dockerfile`, long polling, входящие порты не публикуются.

Особенности контейнерного запуска:

- Внутри сети `DATABASE_URL` и `LITELLM_URL` переопределяются на имена сервисов (`postgres:5432`, `litellm:4000`) - значения из `.env` с `localhost` внутри контейнера не работают.
- В контейнер бота монтируется корень проекта как `/workspace`; файловые инструменты не выходят за его пределы.
- `docker compose up --build` пересобирает бинарь из `vendor/` - сеть при сборке не нужна.

## Запуск CLI

```bash
docker compose up -d postgres litellm searxng
go run -mod=vendor ./cmd/cli
```

CLI - многоходовой REPL: вводите сообщение, получаете ответ, диалог продолжается в общей сессии (история хранится в БД). Опасные действия - запись файлов и shell-команды - требуют подтверждения в терминале: `y` - разрешить один раз, `a` - разрешить и больше не спрашивать до конца запуска, `Enter`/`n` - отказ. Выход - `/exit`.

## Запуск без Docker (бот)

```bash
docker compose up -d postgres litellm
go run -mod=vendor ./cmd/telegram
```

## Песочница shell-команд

При заданном `SHELL_SANDBOX_IMAGE` инструмент `run_command` выполняет команды в изолированном контейнере: без сети (`--network none`), с лимитами 1 ГБ RAM / 2 CPU / 128 процессов, workspace смонтирован в `/workspace`, кэш Go-модулей пробрасывается с хоста. Образ собирается командой:

```bash
docker build -f Dockerfile.sandbox -t assistant-sandbox:latest .
# затем в .env: SHELL_SANDBOX_IMAGE=assistant-sandbox:latest
```

Без переменной команды выполняются в локальной оболочке хоста (PowerShell на Windows, `sh` на Linux/macOS) в пределах каталога проекта.

## Telegram-бот: поведение

- **Доступ.** `TELEGRAM_ALLOWED_USERS` - только числовые id, `@username` не поддерживается (`isAllowed` сравнивает `chat.id` и `from.id`). Пустой список означает доступ всем; при ограничении бот отвечает отказом и подсказывает ваш chat id.
- **Сессии.** Отдельная сессия на чат (`active_channel = "telegram"`), история ограничена `50` сообщениями на ход.
- **Память.** Воспоминания привязаны к первому id из белого списка (или к `"telegram"`), то есть общие для всех чатов.
- **Подтверждения.** `write_file`, `edit_file`, `run_command` требуют нажатия кнопки; ожидание - 5 минут, затем автоматический отказ. Повторное нажатие и чужие callback-запросы игнорируются.
- **Формат.** Ответы отправляются обычным текстом; длинные сообщения разбиваются на части, клавиатура прикрепляется к последней.
- **Команды.** `/start` и `/help` - справка, `/new` - новая сессия, `/status` - текущая сессия и размер истории.
- **Транспорт.** Long polling (`getUpdates`), вебхук не требуется. Если у бота ранее был установлен вебхук, `getUpdates` вернёт 409 - его нужно снять.

## Разработка

```bash
go build -mod=vendor ./...
go vet -mod=vendor ./...
go test -mod=vendor ./internal/... ./cmd/...
gofmt -l cmd internal
```

Зависимости завендорены, сеть при сборке не нужна.
