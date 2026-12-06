# personal-ai-assistant

Персональный AI-ассистент разработчика: Agent Loop на Go, PostgreSQL с `pgvector` для долговременной памяти и шлюз LiteLLM (модели DeepSeek) как единая точка доступа к LLM.

Интерфейсы: CLI (`cmd/cli`), Telegram-бот (`cmd/telegram`), фоновый воркер (`cmd/worker`).

## Возможности

- **Агентный цикл** с вызовом инструментов и ограничением числа шагов (`internal/agent`).
- **Файловые инструменты** в пределах workspace: чтение, запись, правка, поиск, листинг (`internal/tools`).
- **Shell-инструмент** с подтверждением и опциональной изоляцией в docker-песочнице (`Dockerfile.sandbox`).
- **Долговременная память**: факты сохраняются с эмбеддингами и подмешиваются в контекст через pgvector (`internal/memory`).
- **Сжатие истории**: старая часть сессии пересказывается в `sessions.summary`, граница покрытия — `summary_cutoff_message_id`.
- **Telegram-бот**: long polling, белый список по числовым user id, подтверждение опасных действий инлайн-кнопками, сессии на чат.

## Требования

- Docker и Docker Compose (для БД, шлюза и бота).
- Go 1.26+ — только для локального запуска без контейнеров.
- Ключи: `DEEPSEEK_API_KEY`, `GEMINI_API_KEY` (эмбеддинги), `LITELLM_MASTER_KEY`, `TELEGRAM_BOT_TOKEN`.

## Переменные окружения

Значения читаются из `.env` (`internal/config/config.go`). См. `.env.example`.

| Переменная | Обязательна | Назначение |
|---|---|---|
| `DATABASE_URL` | да | Подключение к PostgreSQL |
| `LITELLM_MASTER_KEY` | да | Ключ шлюза; без него `config.Load` падает |
| `LITELLM_URL` | нет | Адрес шлюза, по умолчанию `http://localhost:4000` |
| `DEFAULT_MODEL` | нет | Основная модель, по умолчанию `default-chat` |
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
| `SHELL_SANDBOX_IMAGE` | нет | Образ песочницы; пусто — локальная оболочка |
| `TELEGRAM_BOT_TOKEN` | для бота | Токен от @BotFather |
| `TELEGRAM_ALLOWED_USERS` | нет | Числовые user/chat id через запятую; пусто — доступ всем |
| `MCP_SERVER_COMMAND` | нет | Команда запуска MCP-сервера |
| `MCP_SERVER_ARGS` | нет | Аргументы MCP-сервера |
| `MCP_SERVER_NAME` | нет | Имя MCP-сервера (по умолчанию `default`) |

## Запуск в Docker

```bash
cp .env.example .env      # заполнить ключи
docker compose up -d --build
docker compose logs -f telegram-bot
```

Поднимаются три сервиса:

- `postgres` — `pgvector/pgvector:pg16`, порт хоста `5433`, схема из `init.sql` применяется при первом старте;
- `litellm` — шлюз на порту `4000`, конфигурация в `litellm_config.yaml`;
- `telegram-bot` — собранный из корневого `Dockerfile`, long polling, входящие порты не публикуются.

Особенности контейнерного запуска:

- Внутри сети `DATABASE_URL` и `LITELLM_URL` переопределяются на имена сервисов (`postgres:5432`, `litellm:4000`) — значения из `.env` с `localhost` внутри контейнера не работают.
- В контейнер монтируется корень проекта как `/workspace`; файловые инструменты не выходят за его пределы.
- Тома не переиспользуются: `docker compose up --build` пересобирает бинарь из `vendor/`.

## Запуск без Docker (бот)

```bash
docker compose up -d postgres litellm
go run -mod=vendor ./cmd/telegram
```

## Telegram-бот: поведение

- **Доступ.** `TELEGRAM_ALLOWED_USERS` — только числовые id, `@username` не поддерживается (`isAllowed` сравнивает `chat.id` и `from.id`). Пустой список означает доступ всем; при ограничении бот отвечает отказом и подсказывает ваш chat id.
- **Сессии.** Отдельная сессия на чат (`active_channel = "telegram"`), история ограничена `50` сообщениями на ход.
- **Память.** Воспоминания привязаны к первому id из белого списка (или к `"telegram"`), то есть общие для всех чатов.
- **Подтверждения.** `write_file`, `edit_file`, `run_command` требуют нажатия кнопки; ожидание — 5 минут, затем автоматический отказ. Повторное нажатие и чужие callback-запросы игнорируются.
- **Формат.** Ответы отправляются обычным текстом; длинные сообщения разбиваются на части, клавиатура прикрепляется к последней.
- **Команды.** `/start` и `/help` — справка, `/new` — новая сессия, `/status` — текущая сессия и размер истории.
- **Транспорт.** Long polling (`getUpdates`), вебхук не требуется. Если у бота ранее был установлен вебхук, `getUpdates` вернёт 409 — его нужно снять.

## Разработка

```bash
go build -mod=vendor ./...
go vet -mod=vendor ./...
go test -mod=vendor ./internal/... ./cmd/...
gofmt -l cmd internal
```

Зависимости завендорены, сеть при сборке не нужна.
