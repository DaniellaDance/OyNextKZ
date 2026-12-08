# Архитектура OyNext.kz

## Обзор

```
[Клиент] --events--> [Go API] --store--> [JSON/Postgres]
                          |                 |
                          v                 v
                    [Profile]        [Analytics/AB]
                          |
                          v
                    [Recommend engine] <-- [ONNX model]
                          ^
                          |
                    [Content markup]
```

## Потоки

1. Сбор событий: `POST /v1/events` → валидация → дедуп → антифрод → обновление профиля и суточной статистики.
2. Рекомендации: `POST /v1/recommendations` → правила редакции → скоринг (эвристика + ONNX) → диверсификация по теме/типу → A/B-вариант.
3. Аналитика: `GET /v1/analytics/overview` → агрегаты по tenant/lang + A/B z-test.
4. Разметка: `POST /v1/content/ingest` → детекция языка → темы/теги → статус active/pending_review.

## Хранение (продакшен)

- PostgreSQL + pgvector — профили, контент, правила.
- ClickHouse — события и агрегаты.
- Redis — кэш рекомендаций, лимиты, сессии.
- S3-совместимое хранилище — медиа.

MVP использует атомарный JSON-документ для воспроизводимости без внешних зависимостей.

## Модель

- Фичи: `internal/inference.FeatureNames` (14 фич).
- Эвристический скорер работает без модели.
- ONNX-модель (если задана) вызывается через build-tag `onnx` (CGO) либо через чисто-Go ONNX-рантайм при наличии.
- A/B: детерминированное хеширование subject_id → вариант; z-test по CTR/read_rate.
