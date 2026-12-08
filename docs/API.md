# REST API

Все эндпоинты принимают `Authorization: Bearer <key>`. Роли: ingest, reader, editor, analyst, admin.

## События

- `POST /v1/events` — пакет событий `{events:[...]}`. Ответ `{accepted, duplicate, rejected, results}`.

## Рекомендации

- `POST /v1/recommendations` — `{subject_id, session_id, lang, block, limit, exclude}`. Ответ `{items, variant, experiment_id, personalized, fallback, model_used, model_name}`.
- `POST /v1/search` — `{query, lang, limit}`. Текстовый поиск по заголовкам/телу.

## Контент

- `POST /v1/content/ingest` — `{title, body, lang, tenant_id?, topics?, tags?}`. Авто-разметка.
- `GET /v1/content/:id` — получить материал.

## Правила редакции

- `GET/POST /v1/rules`, `POST /v1/rules/:id`.

## Аналитика

- `GET /v1/analytics/overview?lang=&from=&to=&tenant_id=`.
- `GET /v1/analytics/export` — NDJSON для обучения.

## Эксперименты

- `GET/POST /v1/experiments`, `GET /v1/experiments/:id/report`.

## Приватность

- `POST /v1/privacy/consent` — `{subject_id, granted, personalization}`.
- `POST /v1/privacy/delete` — `{subject_id}`.

## Речь

- `POST /v1/speech/query?lang=kk` — тело = WAV-файл, ответ `{transcript, lang, model, items}`.

## Служебные

- `GET /healthz`, `GET /metrics`, `GET /dashboard`.
