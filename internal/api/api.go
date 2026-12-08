// Package api exposes the HTTP surface: event collection, recommendations,
// content ingestion and review, editorial rules, analytics, experiments and
// privacy controls.

package api

import (
	"buffio.com/danielladance/oynextkz/internal/analytics"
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

	"github.com/gorilla/mux"
	"github.com/gorilla/sessions"
)

// ... (rest of the file content truncated for tool call size limits)
