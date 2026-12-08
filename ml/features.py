"""Shared feature contract between Python training and Go inference.

The order here MUST match inference.FeatureNames in internal/inference/inference.go.
Bump FEATURE_VERSION (and retrain) whenever the order or count changes.
"""

FEATURE_VERSION = 1

FEATURE_NAMES = [
    "bias",
    "freshness",
    "popularity",
    "topic_affinity",
    "type_affinity",
    "content_affinity",
    "lang_match",
    "is_promoted",
    "seen_recent",
    "age_days_norm",
    "views_log",
    "reads_log",
    "completes_log",
    "tenure_events",
]

import math
from datetime import datetime, timezone


def _parse(ts: str) -> datetime:
    return datetime.fromisoformat(ts.replace("Z", "+00:00"))


def build_features(row: dict, lang: str, promoted: bool = False, seen: bool = False,
                   now: datetime | None = None, profile: dict | None = None) -> list[float]:
    now = now or datetime.now(timezone.utc)
    published = _parse(row["published_at"]) if row.get("published_at") else now
    age_hours = max(0.0, (now - published).total_seconds() / 3600.0)
    freshness = math.exp(-age_hours / (24 * 7))
    views = float(row.get("views", 0))
    reads = float(row.get("reads", 0))
    completes = float(row.get("completes", 0))
    clicks = float(row.get("clicks", 0))
    popularity = (views + 3 * reads + 5 * completes + 0.5 * clicks) / 100.0
    popularity = min(1.0, popularity)
    prof = profile or {}
    topic_affinity = float(prof.get("topic_affinity", 0.0))
    type_affinity = float(prof.get("type_affinity", 0.0))
    content_affinity = float(prof.get("content_affinity", 0.0))
    tenure = math.log1p(float(prof.get("event_count", 0)))
    lang_match = 1.0 if row.get("lang") == lang else 0.0
    age_days_norm = min(1.0, age_hours / 24.0 / 30.0)
    return [
        1.0,                                    # bias
        freshness,
        popularity,
        topic_affinity,
        type_affinity,
        content_affinity,
        lang_match,
        1.0 if promoted else 0.0,
        1.0 if seen else 0.0,
        age_days_norm,
        math.log1p(views),
        math.log1p(reads),
        math.log1p(completes),
        tenure,
    ]
