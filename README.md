# OyNext.kz

Платформа персонализации и рекомендаций медиаконтента с ИИ и аналитикой аудитории.
Языки: қазақша (kk), русский (ru), English (en).

## Архитектура

- 90% системы — Go-бэкенд: приём событий, профили, рекомендации, аналитика, A/B-тесты, REST API, дашборд, логирование.
- Тяжёлая аналитика и обучение моделей — Python (`ml/`), модель экспортируется в ONNX и запускается внутри Go-сервиса для быстрых предсказаний.
- Казахский язык: кириллица и латиница (алфавит 2021 г.), агглютинативная морфология (префиксное сопоставление основ), разметка тем.
- Речь: WAV-парсер + CTC-декодер + ONNX-шов для казахскоязычной ASR-модели.
- Хранение: атомарный JSON-документ (MVP); документ можно держать в PostgreSQL (build tag `postgres`, см. [docs/STORAGE.md](docs/STORAGE.md)); в продакшене — PostgreSQL + pgvector, ClickHouse, Redis.

## Запуск

```bash
go mod download   # зависимости уже в go.mod/go.sum; для onnx-сборки: go mod tidy -tags onnx
go run ./cmd/oynext -addr :8080 -data data/oynext.json
# при первом запуске создаётся демо-тенант и ключи
```

Демо-ключи: `demo-ingest-key`, `demo-reader-key`, `demo-editor-key`, `demo-analyst-key`, `demo-admin-key`.

Дашборд: http://localhost:8080/dashboard

## Переменные окружения

- `OYNEXT_ONNX_MODEL` — путь к ONNX-модели ранкера (опционально).
- `OYNEXT_MODEL_WEIGHT` — вес модели в бленде (0..1, по умолчанию 0.4).
- `OYNEXT_ASR_MODEL` — путь к ONNX ASR-модели (опционально).
- `OYNEXT_ASR_VOCAB` — путь к файлу словаря (опционально).

## ONNX (опционально, build tag `onnx`)

По умолчанию сервис собирается на стандартной библиотеке и использует
эвристический скорер. Модель ранкера и ASR работают через ONNX Runtime, если
собрать бинарник с тегом `onnx`:

```bash
CGO_ENABLED=1 go build -tags onnx ./...
```

Нужен ONNX Runtime 1.32+; путь к shared library задаёт `OYNEXT_ONNXRUNTIME_LIB`.
Установка, обучение модели (`ml/train.py`) и контракт ONNX-шва описаны в
[docs/ONNX.md](docs/ONNX.md).

## Тесты

```bash
go test ./...        # юнит- и интеграционные тесты без ONNX
go vet ./...         # статические проверки
go test -race ./...  # то же с детектором гонок (так гоняет CI)
```

`go test ./...` включает интеграционные тесты в `cmd/oynext`: они собирают
бинарник, поднимают сервер на свободном порту с демо-ключами и проверяют
`/healthz`, `/readyz`, `/metrics` и `/v1/recommendations`.

ONNX-тесты (`internal/inference`, `internal/speech`) запускают реальный инференс и
не скипаются, если установлен ONNX Runtime:

```bash
CGO_ENABLED=1 OYNEXT_ONNXRUNTIME_LIB=/path/libonnxruntime.so.1.32.0 \
  go test -count=1 -tags onnx ./internal/inference/ ./internal/speech/
```

Чтобы прогнать их на обученной модели, задайте
`OYNEXT_ONNX_MODEL=$PWD/ml/models/ranker.onnx`. Подробности: [docs/ONNX.md](docs/ONNX.md).

## Docker

```bash
docker compose up --build
```

## Структура

- `internal/model` — доменные типы
- `internal/store` — атомарное JSON-хранилище
- `internal/content` — разметка контента (3 языка)
- `internal/events` — приём событий, дедуп, антифрод
- `internal/profile` — профили пользователей
- `internal/recommend` — рекомендации, правила, диверсификация, поиск
- `internal/analytics` — отчёты, A/B z-test
- `internal/abtest` — бакетинг
- `internal/auth` — ключи и роли
- `internal/inference` — ONNX-шов + эвристический скорер
- `internal/speech` — WAV, CTC, ASR-шов
- `internal/api` — HTTP API + дашборд
- `internal/seed` — демо-данные
- `ml/` — обучение и экспорт ONNX
- `cmd/oynext`, `cmd/loadgen` — сервер и генератор нагрузки

## Приватность

Согласие хранится явно; персонализация возможна только при `personalization=true`.
Удаление профиля: `POST /v1/privacy/delete`. Отчёты агрегированы по tenant/lang, без PII.
