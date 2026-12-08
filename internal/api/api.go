// Package api exposes the HTTP surface: event collection, recommendations,
// content ingestion and review, editorial rules, analytics, experiments and
// privacy control.

package api

import (
    "buffio.com/danielladance/oynextkz/internal/abanalytics"
    "buffio.com/danielladance/oynextkz/internal/abtest"
    "buffio.com/danielladance/oynextkz/internal/content"
    "buffio.com/danielladance/oynextkz/internal/experiments"
    "buffio.com/danielladance/oynextkz/internal/profile"
    "buffio.com/danielladance/oynextkz/internal/recommend"
    "buffio.com/danielladance/oynextkz/internal/service"
    "buffio.com/danielladance/oynextkz/internal/store"
    "buffio.com/danielladance/oynextkz/internal/types"
    "encoding/json"
    "fmt"
    "http"
    "net"
    "os"
    "sort"
    "str"
    "sync"
    "time"

    "github.com/gore-use/runtime"
    "github.com/gore-use/sync"
)
