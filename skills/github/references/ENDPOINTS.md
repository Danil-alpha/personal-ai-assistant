# GitHub REST API: шпаргалка

Все пути ниже относительны к `https://api.github.com` (или `GITHUB_API_URL`).
Инструменты: `github_read` для GET, `github_write` для POST/PATCH/PUT/DELETE.
Query-параметры передавай объектом `query`, тело — объектом `body`.

## Соглашения

- `Accept` по умолчанию: `application/vnd.github+json`.
- `per_page` — до 100, страницы — через query `page`.
- В ответе может быть `Next page: <url>` — это следующая страница пагинации.
- Даты в ISO 8601, например `2026-12-06T10:00:00Z`.
- `content` в Contents API — base64; при обновлении нужен текущий `sha`.
- Для поиска кода (`/search/code`) нужен токен.

## Репозитории и ветки

| Действие | Запрос |
|---|---|
| Информация о репозитории | `GET /repos/{owner}/{repo}` |
| Репозитории пользователя | `GET /users/{user}/repos` |
| Ветки | `GET /repos/{owner}/{repo}/branches` |
| Одна ветка | `GET /repos/{owner}/{repo}/branches/{branch}` |
| Создать ветку (git refs) | `POST /repos/{owner}/{repo}/git/refs`, body `{"ref":"refs/heads/name","sha":"<sha>"}` |
| Удалить ветку | `DELETE /repos/{owner}/{repo}/git/refs/heads/{branch}` |
| Содержимое файла | `GET /repos/{owner}/{repo}/contents/{path}`, `accept: application/vnd.github.raw+json` |
| Список файлов каталога | `GET /repos/{owner}/{repo}/contents/{path}` |
| Создать/обновить файл | `PUT /repos/{owner}/{repo}/contents/{path}`, body `{"message":"...","content":"<base64>","sha":"<sha при обновлении>","branch":"main"}` |
| Удалить файл | `DELETE /repos/{owner}/{repo}/contents/{path}`, body `{"message":"...","sha":"<sha>","branch":"main"}` |

## Коммиты и сравнения

| Действие | Запрос |
|---|---|
| Коммиты | `GET /repos/{owner}/{repo}/commits`, query `{"sha":"main","per_page":"30"}` |
| Один коммит | `GET /repos/{owner}/{repo}/commits/{sha}` |
| Diff/статус коммита | `GET /repos/{owner}/{repo}/commits/{sha}`, `accept: application/vnd.github.diff` |
| Сравнить | `GET /repos/{owner}/{repo}/compare/{base}...{head}` |
| Проверки коммита | `GET /repos/{owner}/{repo}/commits/{ref}/check-runs` |
| Статусы коммита | `GET /repos/{owner}/{repo}/commits/{ref}/status` |

## Issues

| Действие | Запрос |
|---|---|
| Список | `GET /repos/{owner}/{repo}/issues`, query `{"state":"open","labels":"bug","per_page":"30"}` |
| Один | `GET /repos/{owner}/{repo}/issues/{number}` |
| Создать | `POST /repos/{owner}/{repo}/issues`, body `{"title":"...","body":"...","labels":["bug"],"assignees":["login"]}` |
| Изменить/закрыть | `PATCH /repos/{owner}/{repo}/issues/{number}`, body `{"state":"closed"}` |
| Комментарии | `GET /repos/{owner}/{repo}/issues/{number}/comments` |
| Добавить комментарий | `POST /repos/{owner}/{repo}/issues/{number}/comments`, body `{"body":"..."}` |
| Добавить labels | `POST /repos/{owner}/{repo}/issues/{number}/labels`, body `{"labels":["bug"]}` |
| Убрать label | `DELETE /repos/{owner}/{repo}/issues/{number}/labels/{name}` |
| Исполнители | `POST /repos/{owner}/{repo}/issues/{number}/assignees`, body `{"assignees":["login"]}` |

## Pull requests

| Действие | Запрос |
|---|---|
| Список | `GET /repos/{owner}/{repo}/pulls`, query `{"state":"open","per_page":"30"}` |
| Один | `GET /repos/{owner}/{repo}/pulls/{number}` |
| Файлы PR | `GET /repos/{owner}/{repo}/pulls/{number}/files` |
| Коммиты PR | `GET /repos/{owner}/{repo}/pulls/{number}/commits` |
| Diff PR | `GET /repos/{owner}/{repo}/pulls/{number}`, `accept: application/vnd.github.diff` |
| Создать | `POST /repos/{owner}/{repo}/pulls`, body `{"title":"...","head":"branch","base":"main","body":"...","draft":false}` |
| Изменить | `PATCH /repos/{owner}/{repo}/pulls/{number}`, body `{"title":"...","body":"...","state":"closed","base":"main"}` |
| Merge | `PUT /repos/{owner}/{repo}/pulls/{number}/merge`, body `{"merge_method":"merge|squash|rebase","commit_title":"..."}` |
| Отзывы | `GET /repos/{owner}/{repo}/pulls/{number}/reviews` |
| Создать отзыв | `POST /repos/{owner}/{repo}/pulls/{number}/reviews`, body `{"event":"APPROVE|REQUEST_CHANGES|COMMENT","body":"..."}` |
| Комментарий к строке | `POST /repos/{owner}/{repo}/pulls/{number}/comments`, body `{"body":"...","commit_id":"<sha>","path":"file.go","line":10,"side":"RIGHT"}` |
| Запросить ревьюеров | `POST /repos/{owner}/{repo}/pulls/{number}/requested_reviewers`, body `{"reviewers":["login"]}` |

## Releases и теги

| Действие | Запрос |
|---|---|
| Список релизов | `GET /repos/{owner}/{repo}/releases` |
| Последний релиз | `GET /repos/{owner}/{repo}/releases/latest` |
| Создать релиз | `POST /repos/{owner}/{repo}/releases`, body `{"tag_name":"v1.0.0","target_commitish":"main","name":"...","body":"...","draft":false,"prerelease":false}` |
| Теги | `GET /repos/{owner}/{repo}/tags` |

## GitHub Actions

| Действие | Запрос |
|---|---|
| Workflow runs | `GET /repos/{owner}/{repo}/actions/runs`, query `{"branch":"main","status":"failure","per_page":"10"}` |
| Один run | `GET /repos/{owner}/{repo}/actions/runs/{run_id}` |
| Jobs run | `GET /repos/{owner}/{repo}/actions/runs/{run_id}/jobs` |
| Логи job | `GET /repos/{owner}/{repo}/actions/jobs/{job_id}/logs` |
| Повторить run | `POST /repos/{owner}/{repo}/actions/runs/{run_id}/rerun` |
| Отменить run | `POST /repos/{owner}/{repo}/actions/runs/{run_id}/cancel` |
| Workflows | `GET /repos/{owner}/{repo}/actions/workflows` |

## Поиск

`q` использует qualifiers GitHub Search.

| Что | Запрос и пример `q` |
|---|---|
| Issues и PR | `GET /search/issues`, `q = repo:owner/repo is:issue is:open label:bug` |
| Репозитории | `GET /search/repositories`, `q = language:go stars:>100` |
| Код | `GET /search/code`, `q = repo:owner/repo "func main"` (нужен токен) |
| Коммиты | `GET /search/commits`, `q = repo:owner/repo author:login` |
| Пользователи | `GET /search/users`, `q = location:Berlin` |

## Пользователи, организации, лимиты

| Действие | Запрос |
|---|---|
| Текущий пользователь | `GET /user` |
| Пользователь | `GET /users/{login}` |
| Организация | `GET /orgs/{org}` |
| Репозитории организации | `GET /orgs/{org}/repos` |
| Лимит запросов | `GET /rate_limit` |
| Участники репозитория | `GET /repos/{owner}/{repo}/collaborators` |

## Ошибки

- `401 Unauthorized` — токен отсутствует или неверен.
- `403 Forbidden` — нет прав либо исчерпан лимит; смотри `Rate limit remaining` и `reset`.
- `404 Not Found` — объект не существует или у токена нет доступа к приватному репозиторию.
- `422 Unprocessable Entity` — неверные поля или конфликт; прочитай `message` и `errors` в теле.
- `409 Conflict` — например, ветка PR уже существует или merge невозможен.
