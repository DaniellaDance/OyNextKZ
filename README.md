# OyNext.kz

Платформа персонализации и рекомендаций медиаконтента с ИИ и аналитикой аудитории.
Языки: қазақша (kk), русский (ru), English (en).

## Архитектура

- 90% системы — Go-бэкенд: приём событий, профили, рекомендации, аналитика, A/B-тесты, REST API, дашборд, логирование.
- Тяжёлая аналитика и обучение моделей — Python (`ml/`), модель экспортируется в ONNX и запускается внутри Go-сервиса для быстрых предсказаний.
- Казахский язык: кириллица и латиница (алфавит 2021 г.), агглютинативная морфология (префиксное сопоставление основ), разметка тем.
- Речь: WAV-парсер + CTC-декодер + ONNX-шов для казахскоязычной ASR-модели.
- Хранение: атомарный JSON-документ (MVP); в продакшене — PostgreSQL + pgvector, ClickHouse, Redis.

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

По умолчанию сборка использует только стандартную библиотеку Go (`go build ./...`),
ONNX-шов отключён и используется эвристический скорер. Чтобы включить ONNX-модель:

1. Установите ONNX Runtime (shared library):
   - Linux (x86_64): скачайте релиз с https://github.com/microsoft/onnxruntime/releases
     и положите `libonnxruntime.so*` в `/usr/local/lib` (или укажите путь через
     `OYNEXT_ONNXRUNTIME_LIB`).
   - macOS: `brew install onnxruntime`.
   - Windows: скачайте DLL и добавьте каталог в `PATH`.
2. Соберите с тегом:

```bash
CGO_ENABLED=1 go build -tags onnx ./...
```

Переменная `OYNEXT_ONNXRUNTIME_LIB` указывает путь к shared library, если она не
находится в системном пути загрузчика.

## Тесты

```bash
go test ./...
```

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
