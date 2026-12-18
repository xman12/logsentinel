# LogSentinel

**LogSentinel** — self-hosted AI-сервис на **Go + SQLite + React** для автоматического мониторинга логов (**Grafana Loki**) и графиков наблюдаемости (**Prometheus / VictoriaMetrics / Thanos**), сопоставления сбоев с исходным кодом проекта (**локальная папка или GitLab**) и выдачи структурированного вердикта: **нужна ли реакция команды, в чём причина и что именно делать**.

```text
Grafana (Loki logs + Prometheus graphs)
   │
   ▼
1. Сборщик + контекст (±15 строк) / Детектор аномалий (spike, trend, threshold)
   │
   ▼
2. Fingerprinting и дедупликация (повторяющиеся ошибки не тратят токены LLM)
   │
   ▼
3. Read-only AI-агент по коду (git grep, read_file, list_files, git log)
   │   • Локальная папка (без токенов) или GitLab URL + Token
   │   • Локальные LLM (Ollama, vLLM, LM Studio) или внешние (OpenAI, OpenRouter, Claude)
   ▼
4. Веб-интерфейс с лентой инцидентов, графиками аномалий и ссылками на код
```

---

## Интерфейс

Лента инцидентов: severity, нужна ли реакция, проект и исходный лог.

![Лента инцидентов](docs/screenshots/incidents.png)

Разбор инцидента: причина, что сделать и место в коде.

![Разбор инцидента](docs/screenshots/incident-detail.png)

Поиск строк в Loki по проекту, channel и дате. У строки с `traceId` есть переход в трейс.

![Поиск логов](docs/screenshots/log-search.png)

Трейс Jaeger: где сломалось, дерево span и длительность.

![Трейсы Jaeger](docs/screenshots/traces.png)

Графики Prometheus: импорт панелей дашборда и детекторы spike / trend / threshold.

![Графики и метрики](docs/screenshots/metrics.png)

Проект связывает LogQL, источник кода и профиль LLM.

![Проекты](docs/screenshots/projects.png)

Подключения Grafana и профили LLM, включая локальные и облачные пресеты.

![Подключения](docs/screenshots/connections.png)

Расход токенов по дням, проектам и моделям.

![Расход токенов](docs/screenshots/usage.png)

---

## Возможности

* **Логи из Grafana Loki:**
  * Поддержка авторизации в Grafana **по логину и паролю** (HTTP Basic Auth + авто-логин через `POST /login` с cookie `grafana_session` + fallback на `/api/frontend/settings` для роли `Viewer`) или через **Service Account Token**.
  * Интерактивный подборщик **LogQL** прямо в форме создания проекта: автозагрузка лейблов и имён сервисов из Loki + кнопка **«Предпросмотр»** последних строк лога.
  * Автоматическая подгрузка контекстных строк вокруг ошибки и regex-фильтры шума.
  * Дедупликация (fingerprinting) — одинаковые падения схлопываются в один инцидент со счётчиком `occurrences`.
* **Графики и метрики (Prometheus / VictoriaMetrics / Thanos):**
  * **Импорт панелей по ссылке на дашборд Grafana** (включая подстановку `var-*` переменных из URL и шаблонных переменных дашборда) — выбор нужных графиков галочками.
  * 3 встроенных математических детектора в Go (без затрат на LLM, пока графики в норме):
    * `spike` — резкие всплески и провалы (Z-score относительно baseline),
    * `trend` — монотонный рост (утечки памяти, горутин, lag очередей),
    * `threshold` — выход за `min` / `max` пороги.
  * При аномалии автоматически подтягиваются коррелированные логи из Loki за окно инцидента и запускается разбор по коду и свежим коммитам (`git log`).
  * Встроенный SVG-график прямо в карточке инцидента.
* **Доступ к исходному коду:**
  * **Локальная папка** (в Docker монтируется в `/repos`) — работает без GitLab-токена и даже без `.git`. Для кнопки «Исправить в ветке» каталог должен быть доступен на запись: сервис создаёт ветку в `.git` и не переключает текущую ветку.
  * **GitLab** (`gitlab.com` и self-hosted) по HTTPS + Personal/Project Access Token (`read_repository`). Токен передаётся эфемерно и не сохраняется в `.git/config`.
* **Локальные и облачные LLM:**
  * **OpenAI-compatible API** — Ollama, vLLM, LM Studio, OpenAI, OpenRouter, DeepSeek и др.
  * **Anthropic native API** — модели Claude.
  * Два режима анализа: **Agentic Tool Calling** (агент сам ищет и читает код/коммиты) и автоматический **Context-first fallback** для локальных моделей без надёжного function calling.
  * Встроенный **PII / Secret Scrubber** (маскирует JWT, Bearer-токены, пароли в DSN, API-ключи и email перед отправкой во внешнюю LLM).
* **Безопасность и хранение:**
  * Один файл **SQLite** (pure-Go `modernc.org/sqlite`, WAL-режим, без CGO).
  * Все сохранённые токены, пароли и API-ключи шифруются локально (**AES-256-GCM**).
  * Веб-интерфейс встроен прямо в Go-бинарник (`embed.FS`), на странице инцидентов работает автообновление (5 / 10 / 30 / 60 сек).

---

## Быстрый запуск в Docker (рекомендуется)

```bash
docker compose up -d --build
```

По умолчанию сервис стартует на **[http://localhost:8080](http://localhost:8080)**.

### Выбор порта и папки с локальными проектами

Если порт `8080` занят или проекты лежат в другой директории:

```bash
LOGSENTINEL_PORT=8085 LOCAL_REPOS_DIR=~/code docker compose up -d --build
```

Папка `LOCAL_REPOS_DIR` (по умолчанию `${HOME}/code`) монтируется внутрь контейнера в `/repos` с правом записи. Это нужно, чтобы «Исправить в ветке» могла создать ветку в `.git`. Рабочая копия и текущая ветка при этом не переключаются.

### Работа с локальной LLM (Ollama / LM Studio)

* **Если Ollama запущена на хосте:** в профиле LLM укажи Base URL:
  ```text
  http://host.docker.internal:11434/v1
  ```
* **Если хочешь поднять Ollama прямо в Docker:**
  ```bash
  docker compose --profile ollama up -d --build
  docker exec -it logsentinel-ollama ollama pull qwen2.5-coder:14b
  ```
  В профиле LLM укажи Base URL `http://ollama:11434/v1`.

### Полезные Docker-команды

```bash
make docker-up      # собрать и запустить
make docker-logs    # смотреть логи контейнера
make docker-down    # остановить
```

---

## Локальный запуск без Docker

Требования: **Go 1.26+**, **Node.js 20+**, **git**.

```bash
# Собрать React SPA и Go-бинарник (bin/logsentinel)
make build

# Запустить сервер (UI на http://localhost:8080)
./bin/logsentinel
```

Режим разработки (горячая перезагрузка фронтенда):

```bash
# Терминал 1: Go API на :8080
make dev-go

# Терминал 2: Vite dev server на :5173 (проксирует /api -> :8080)
make dev-web
```

Запуск тестов:

```bash
make test
```

---

## Первичная настройка в веб-интерфейсе

1. **Вкладка «Подключения»:**
   * Добавь подключение к **Grafana** (выбери **Логин и пароль (Viewer OK)** или **Service Account Token**) и проверь кнопкой **«Проверить»**.
   * Добавь **профиль LLM** (есть быстрые пресеты для Ollama, vLLM/LM Studio, OpenAI, OpenRouter, Claude) и нажми **«Проверить LLM»**.
2. **Вкладка «Проекты»:**
   * Выбери Grafana и Loki datasource — под полем LogQL автоматически загрузятся лейблы и список сервисов из твоего Loki.
   * Выбери свой сервис, проверь выборку кнопкой **«Предпросмотр»**.
   * Укажи источник кода: выбери **локальную папку** из `/repos` в один клик (без токена) или укажи GitLab URL + токен.
   * Нажми **«Создать проект»**, а затем **«Проверить сейчас»**.
3. **Вкладка «Графики» (опционально):**
   * Выбери проект, вставь ссылку на дашборд Grafana (например, `https://grafana.../d/<uid>/...?var-app=billing`) → **«Загрузить»** → отметь нужные графики галочками → **«Подключить выбранные графики»**.
4. **Вкладка «Инциденты» / «Тест анализа»:**
   * Новые инциденты и результаты анализа появляются автоматически (автообновление каждые 10 секунд).
   * Во вкладке **«Тест анализа»** можно вручную вставить любой лог или stacktrace, чтобы сразу проверить разбор агента по коду проекта.

---

## Переменные окружения

| Переменная | По умолчанию | Описание |
|---|---|---|
| `LOGSENTINEL_ADDR` | `:8080` | Адрес и порт HTTP-сервера внутри процесса/контейнера |
| `LOGSENTINEL_PORT` | `8080` | Внешний порт хоста в `docker-compose.yml` |
| `LOGSENTINEL_DATA_DIR` | `./data` (`/data` в Docker) | Директория для SQLite БД, ключа `.secret.key` и кэша Git-клонов |
| `LOGSENTINEL_DB_PATH` | `<DATA_DIR>/logsentinel.db` | Путь к файлу SQLite |
| `LOGSENTINEL_REPOS_DIR` | `<DATA_DIR>/repos` | Директория кэша удалённых GitLab-репозиториев |
| `LOGSENTINEL_LOCAL_REPOS_DIR` | `/repos` | Корневая папка для списка локальных репозиториев в UI |
| `LOCAL_REPOS_DIR` | `${HOME}/code` | Папка хоста, монтируемая в `/repos` в `docker-compose.yml` |
| `LOGSENTINEL_ENCRYPTION_KEY` | *(автогенерация)* | Свой ключ шифрования секретов (AES-256-GCM) |
| `LOGSENTINEL_LOG_LEVEL` | `info` | Уровень логирования (`info` / `debug`) |

---

## Структура проекта

```text
cmd/server/             # Точка входа (HTTP API + фоновый планировщик + embedded UI)
internal/
  analyzer/             # AI-агент (tool calling + context-first fallback + JSON verdict)
  api/                  # REST API и раздача встроенного SPA
  config/               # Загрузка конфигурации из env
  crypto/               # AES-256-GCM шифрование секретов
  fingerprint/          # Нормализация логов и дедупликация
  grafana/              # Клиент Grafana API (Basic/Session/Token, Loki, Prometheus, Dashboard import)
  llm/                  # Провайдеры LLM (OpenAI-compatible + Anthropic)
  metrics/              # Детекторы аномалий по временным рядам (spike, trend, threshold)
  model/                # Доменные модели
  notifier/             # Интерфейс Notifier (задел под Telegram / Slack / Webhook)
  repo/                 # GitLab clone/fetch и read-only работа с локальными папками
  scrubber/             # Маскировка секретов и PII
  storage/              # SQLite хранилище и миграции
  worker/               # Планировщик опроса проектов и графиков
web/                    # Фронтенд (React + TypeScript + Vite + Tailwind CSS)
Dockerfile              # Multi-stage сборка (Node + Go + Alpine)
docker-compose.yml      # Готовый запуск LogSentinel (+ опциональный профиль ollama)
Makefile                # Сборка, тесты, dev-режим и Docker-команды
```
