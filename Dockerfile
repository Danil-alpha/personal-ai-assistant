# Образ для CLI-ассистента и Telegram-бота.
# Сборка статического бинаря с вендоренными зависимостями.
FROM golang:1.26-alpine AS build

RUN apk add --no-cache git ca-certificates

ENV GOCACHE=/tmp/gocache \
    GOMODCACHE=/go/pkg/mod \
    CGO_ENABLED=0

WORKDIR /src

# Сначала только манифесты и vendor - слой кешируется между сборками.
COPY go.mod go.sum ./
COPY vendor ./vendor
COPY cmd ./cmd
COPY internal ./internal

RUN go build -mod=vendor -trimpath -ldflags="-s -w" -o /out/assistant-telegram ./cmd/telegram \
 && go build -mod=vendor -trimpath -ldflags="-s -w" -o /out/assistant-cli ./cmd/cli

# Рантайм: нужен shell, git и базовые утилиты - исполнитель shell-инструментов.
FROM alpine:3.24

RUN apk add --no-cache ca-certificates git bash openssh-client ripgrep \
 && adduser -D -u 1000 assistant

COPY --from=build /out/assistant-telegram /usr/local/bin/assistant-telegram
COPY --from=build /out/assistant-cli /usr/local/bin/assistant-cli

# Рабочая директория агента: сюда монтируется проект, /workspace - корень песочницы файловых инструментов.
WORKDIR /workspace
RUN mkdir -p /workspace && chown -R assistant:assistant /workspace

USER assistant

ENV GOMAXPROCS=2

ENTRYPOINT ["/usr/local/bin/assistant-telegram"]
