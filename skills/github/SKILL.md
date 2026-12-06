---
name: github
description: Работа с GitHub через REST API - просмотр и изменение репозиториев, issues, pull request'ов, коммитов, релизов, workflow runs и поиск. Используй, когда пользователь упоминает GitHub, даёт ссылку на репозиторий, issue или PR либо просит найти, проверить, создать или изменить что-либо на GitHub.
---
# GitHub

## Инструменты

- `github_read` - GET-запросы к GitHub API. Состояние не меняет, подтверждение не нужно.
- `github_write` - POST, PATCH, PUT, DELETE. Меняет состояние на GitHub, поэтому требует подтверждения пользователя и настроенного `GITHUB_TOKEN`.

Путь (`path`) всегда относительный и начинается с `/`, например `/repos/owner/repo/issues`. Полный URL передавать нельзя. Параметры запроса - объект `query` со строковыми значениями. Тело изменяющего запроса - объект `body`.

Токен берётся из переменной окружения `GITHUB_TOKEN`; не проси пользователя присылать токен в чат и не выводи его. Без токена доступны только публичные GET-запросы с низким лимитом, а `github_write` вернёт ошибку.

## Порядок действий

1. Определи `owner/repo` из ссылки или контекста. Если репозиторий неоднозначен, уточни у пользователя.
2. Перед изменением прочитай текущее состояние через `github_read`: номер issue/PR, текущие labels, состояние, `sha` файла.
3. Для изменения кратко сформулируй, что будет сделано, и вызови `github_write`. Подтверждение запросит интерфейс: в CLI - в терминале, в Telegram - кнопками. Если пользователь отказал, не повторяй вызов, а спроси, как поступить.
4. Ответь кратко и дай ссылку на созданный или изменённый объект (`html_url` из ответа).

## Частые запросы

Чтение:

- репозиторий: `GET /repos/{owner}/{repo}`;
- issues: `GET /repos/{owner}/{repo}/issues`, query `{"state":"open","per_page":"30"}`;
- issue с комментариями: `GET /repos/{owner}/{repo}/issues/{number}` и `/comments`;
- pull request'ы: `GET /repos/{owner}/{repo}/pulls`; файлы PR - `/pulls/{number}/files`; diff - `accept: application/vnd.github.diff`;
- коммиты: `GET /repos/{owner}/{repo}/commits`, конкретный - `/commits/{sha}`;
- релизы: `GET /repos/{owner}/{repo}/releases`;
- запуски Actions: `GET /repos/{owner}/{repo}/actions/runs`, query `{"per_page":"10"}`;
- файл: `GET /repos/{owner}/{repo}/contents/{path}` с `accept: application/vnd.github.raw+json`;
- поиск: `GET /search/issues` или `/search/repositories` с `query {"q":"repo:owner/repo is:issue is:open ..."}`;
- проверка токена и лимитов: `GET /user`, `GET /rate_limit`.

Изменение:

- создать issue: `POST /repos/{owner}/{repo}/issues`, body `{"title":"...","body":"...","labels":["bug"]}`;
- комментарий: `POST /repos/{owner}/{repo}/issues/{number}/comments`, body `{"body":"..."}`;
- закрыть/переоткрыть issue или PR: `PATCH /repos/{owner}/{repo}/issues/{number}` (или `/pulls/{number}`), body `{"state":"closed"}`;
- labels: `POST /repos/{owner}/{repo}/issues/{number}/labels`, body `{"labels":["bug"]}`;
- создать PR: `POST /repos/{owner}/{repo}/pulls`, body `{"title":"...","head":"branch","base":"main","body":"..."}`;
- смержить PR: `PUT /repos/{owner}/{repo}/pulls/{number}/merge`, body `{"merge_method":"squash"}`;
- создать релиз: `POST /repos/{owner}/{repo}/releases`, body `{"tag_name":"v1.0.0","name":"...","body":"..."}`;
- обновить файл: `PUT /repos/{owner}/{repo}/contents/{path}`, body `{"message":"...","content":"<base64>","sha":"<текущий sha>","branch":"main"}`.

Полный список путей и полей - в `references/ENDPOINTS.md`; читай его через `read_file`, только если нужного запроса нет выше.

## Правила

- Пагинация: в ответе бывает строка `Next page: <url>`. Не запрашивай следующую страницу без необходимости; не уходи в бесконечный цикл. `per_page` - не больше 100.
- Ошибка 404 у приватного репозитория чаще всего означает отсутствие прав у токена, а не отсутствие объекта. 401/403 - проверь токен и лимит (в ответе есть `Rate limit remaining`).
- Не выполняй необратимые действия (удаление репозитория или ветки, merge, закрытие чужих PR/issue) без явной просьбы пользователя. Подтверждение интерфейса - вторая линия защиты, а не замена намерению пользователя.
- Не пушь коммиты и не меняй код напрямую, если пользователь просил только посмотреть. Для изменений кода предпочитай ветку и pull request.
- Секреты, токены и содержимое приватных файлов не выводи в ответ.
