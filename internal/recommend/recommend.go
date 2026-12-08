// Package recommend implements the hot recommendation path: candidate
// generation, scoring, editorial overrides, diversity, explanations, A/B
// variant handling, the resilient "popular + fresh" fallback and text search.
package recommend

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/DaniellaDance/OyNextKZ/internal/abtest"
	"github.com/DaniellaDance/OyNextKZ/internal/content"
	"github.com/DaniellaDance/OyNextKZ/internal/inference"
	"github.com/DaniellaDance/OyNextKZ/internal/model"
)

// Limits of one recommendation request.
const (
	DefaultLimit = 10
	MaxLimit     = 50
	maxPerTopic  = 2
)

// Request is the input of the recommendation engine.
type Request struct {
	TenantID   string
	SubjectID  string
	SessionID  string
	Lang       string
	Block      string
	Limit      int
	ExcludeIDs []string
}

// Options configure model blending for one call.
type Options struct {
	Scorer     inference.Scorer
	ModelWeight float64
}

// Item is one recommended content item with its explanation.
type Item struct {
	ContentID string   `json:"content_id"`
	Title     string   `json:"reason"