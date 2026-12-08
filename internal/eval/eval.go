// Package eval is an offline evaluation harness for the OyNext recommendation
// pipeline. It replays a log of behavioural events, builds subject profiles up
// to a per-subject chronological cutoff, generates recommendations with a
// candidate scorer and a baseline scorer, and reports NDCG@K and MRR.
package eval

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"os"
	"sort"
	"time"

	"github.com/DaniellaDance/OyNextKZ/internal/events"
	"github.com/DaniellaDance/OyNextKZ/internal/inference"
	"github.com/DaniellaDance/OyNextKZ/internal/model"
	"github.com/DaniellaDance/OyNextKZ/internal/recommend"
	"github.com/DaniellaDance/OyNextKZ/internal/store"
)

// Config tunes one evaluation run.
type Config struct {
	TenantID    string
	K           int
	TrainRatio  float64
	Candidate   inference.Scorer
	Baseline    inference.Scorer
	ModelWeight float64
	Now         time.Time
}

// Metrics aggregates ranking quality over subjects.
type Metrics struct {
	Subjects int     `json:"subjects"`
	NDCG     float64 `json:"ndcg_at_k"`
	MRR      float64 `json:"mrr"`
	Hits     int     `json:"subjects_with_hit"`
}

// Report is the full evaluation output.
type Report struct {
	K           int     `json:"k"`
	Candidate   Metrics `json:"candidate"`
	Baseline    Metrics `json:"baseline"`
	LiftNDCGPct float64 `json:"lift_ndcg_pct"`
	LiftMRPct   float64 `json:"lift_mrr_pct"`
}

// DefaultConfig returns sensible defaults.
func DefaultConfig() Config {
	return Config{K: 10, TrainRatio: 0.8, ModelWeight: 0.4}
}

// Evaluate replays the logged events and returns the report.
func Evaluate(ctx context.Context, st *model.State, logged []model.Event, cfg Config) (Report, error) {
	if cfg.K <= 0 {
		cfg.K = 10
	}
	if cfg.TrainRatio <= 0 || cfg.TrainRatio >= 1 {
		cfg.TrainRatio = 0.8
	}
	if cfg.Candidate == nil {
		cfg.Candidate = inference.Heuristic()
	}
	if cfg.ModelWeight <= 0 || cfg.ModelWeight > 1 {
		cfg.ModelWeight = 0.4
	}
	if cfg.Now.IsZero() {
		for _, e := range logged {
			if e.Timestamp.After(cfg.Now) {
				cfg.Now = e.Timestamp
			}
		}
		if cfg.Now.IsZero() {
			cfg.Now = time.Now().UTC()
		}
	}

	type key struct{ tenant, subject string }
	groups := map[key][]model.Event{}
	for _, e := range logged {
		if cfg.TenantID != "" && e.TenantID != cfg.TenantID {
			continue
		}
		if e.SubjectID == "" {
			continue
		}
		k := key{e.TenantID, e.SubjectID}
		groups[k] = append(groups[k], e)
	}

	candAgg := agg{}
	baseAgg := agg{}
	for k, evs := range groups {
		sort.Slice(evs, func(i, j int) bool { return evs[i].Timestamp.Before(evs[j].Timestamp) })
		n := len(evs)
		split := int(float64(n) * cfg.TrainRatio)
		if split < 1 {
			split = 1
		}
		if split >= n {
			split = n - 1
		}
		if split < 1 || n-split < 1 {
			continue
		}
		train := evs[:split]
		test := evs[split:]

		truth := map[string]float64{}
		for _, e := range test {
			w := relevanceWeight(e.Type)
			if w <= 0 {
				continue
			}
			if w > truth[e.ContentID] {
				truth[e.ContentID] = w
			}
		}
		if len(truth) == 0 {
			continue
		}

		clone, err := cloneState(st)
		if err != nil {
			return Report{}, err
		}
		sk := model.SubjectKey(k.tenant, k.subject)
		now0 := train[0].Timestamp
		if now0.IsZero() {
			now0 = cfg.Now
		}
		clone.Consents[sk] = model.Consent{TenantID: k.tenant, SubjectID: k.subject, Granted: true, Personalization: true, UpdatedAt: now0}
		delete(clone.Profiles, sk)
		clone.SeenEvents = map[string]int64{}

		lim := events.NewLimiter(1000000)
		for _, e := range train {
			now := e.Timestamp
			if now.IsZero() {
				now = now0
			}
			events.Process(clone, e, lim, events.DefaultConfig(), now)
		}

		lang := "ru"
		if p, ok := clone.Profiles[sk]; ok && model.ValidLang(p.Lang) {
			lang = p.Lang
		}

		nowEval := cfg.Now
		if nowEval.IsZero() {
			nowEval = train[len(train)-1].Timestamp
		}
		if nowEval.IsZero() {
			nowEval = time.Now().UTC()
		}

		for _, scorer := range []struct {
			s   inference.Scorer
			agg *agg
		}{{cfg.Candidate, &candAgg}, {cfg.Baseline, &baseAgg}} {
			resp := recommend.Generate(ctx, clone, recommend.Request{
				TenantID:  k.tenant,
				SubjectID: k.subject,
				Lang:      lang,
				Block:     "home_top",
				Limit:     cfg.K,
			}, nowEval, recommend.Options{Scorer: scorer.s, ModelWeight: cfg.ModelWeight})
			ndcg := ndcgAtK(resp.Items, truth, cfg.K)
			mrr := mrrAtK(resp.Items, truth, cfg.K)
			scorer.agg.add(ndcg, mrr)
		}
	}

	report := Report{K: cfg.K}
	report.Candidate = candAgg.toMetrics()
	report.Baseline = baseAgg.toMetrics()
	if report.Baseline.NDCG > 0 {
		report.LiftNDCGPct = (report.Candidate.NDCG - report.Baseline.NDCG) / report.Baseline.NDCG * 100
	}
	if report.Baseline.MRR > 0 {
		report.LiftMRPct = (report.Candidate.MRR - report.Baseline.MRR) / report.Baseline.MRR * 100
	}
	return report, nil
}

// LoadEvents reads logged events from a JSON file. Accepts either a bare array
// or an object {"events":[...]}.
func LoadEvents(path string) ([]model.Event, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var arr []model.Event
	if err := json.Unmarshal(b, &arr); err == nil {
		return arr, nil
	}
	var wrap struct {
		Events []model.Event `json:"events"`
	}
	if err := json.Unmarshal(b, &wrap); err != nil {
		return nil, err
	}
	return wrap.Events, nil
}

// SyntheticEvents generates a deterministic log of behavioural events for the
// demo tenant, useful for smoke-testing the harness without external data.
func SyntheticEvents(st *model.State, tenantID string, subjects, eventsPerSubject int, seedVal int64, now time.Time) []model.Event {
	rng := rand.New(rand.NewSource(seedVal))
	if now.IsZero() {
		now = time.Now().UTC()
	}
	contentIDs := make([]string, 0)
	for id, c := range st.Contents {
		if c.TenantID == tenantID && c.Status == model.StatusActive {
			contentIDs = append(contentIDs, id)
		}
	}
	if len(contentIDs) == 0 {
		return nil
	}
	out := make([]model.Event, 0, subjects*eventsPerSubject)
	for si := 0; si < subjects; si++ {
		subject := fmt.Sprintf("synth-%d", si)
		anchor := contentIDs[rng.Intn(len(contentIDs))]
		for ei := 0; ei < eventsPerSubject; ei++ {
			cid := contentIDs[rng.Intn(len(contentIDs))]
			if rng.Float64() < 0.4 {
				cid = anchor
			}
			etype := "view"
			r := rng.Float64()
			switch {
			case r < 0.15:
				etype = "complete"
			case r < 0.4:
				etype = "read"
			case r < 0.6:
				etype = "click"
			}
			ts := now.Add(-time.Duration((eventsPerSubject-ei)*6) * time.Hour).Add(time.Duration(rng.Intn(30)) * time.Minute)
			out = append(out, model.Event{
				EventID:   fmt.Sprintf("synth-%d-%d", si, ei),
				TenantID:  tenantID,
				SubjectID: subject,
				ContentID: cid,
				Type:      etype,
				Lang:      "ru",
				Timestamp: ts,
			})
		}
	}
	return out
}

type agg struct {
	n    int
	ndcg  float64
	mrr  float64
	hits int
}

func (a *agg) add(ndcg, mrr float64) {
	a.n++
	a.ndcg += ndcg
	a.mrr += mrr
	if mrr > 0 {
		a.hits++
	}
}

func (a *agg) toMetrics() Metrics {
	m := Metrics{Subjects: a.n, Hits: a.hits}
	if a.n > 0 {
		m.NDCG = a.ndcg / float64(a.n)
		m.MRR = a.mrr / float64(a.n)
	}
	return m
}

func cloneState(st *model.State) (*model.State, error) {
	b, err := json.Marshal(st)
	if err != nil {
		return nil, err
	}
	out := store.NewState()
	if err := json.Unmarshal(b, out); err != nil {
		return nil, err
	}
	if out.Tenants == nil {
		out.Tenants = map[string]model.Tenant{}
	}
	if out.Contents == nil {
		out.Contents = map[string]model.Content{}
	}
	if out.Profiles == nil {
		out.Profiles = map[string]model.Profile{}
	}
	if out.Consents == nil {
		out.Consents = map[string]model.Consent{}
	}
	if out.Daily == nil {
		out.Daily = map[string]model.DailyStat{}
	}
	if out.SeenEvents == nil {
		out.SeenEvents = map[string]int64{}
	}
	return out, nil
}

func relevanceWeight(t string) float64 {
	switch t {
	case model.EventComplete:
		return 3
	case model.EventRead:
		return 2
	case model.EventClick:
		return 1
	case model.EventView:
		return 0.25
	}
	return 0
}

func ndcgAtK(items []recommend.Item, truth map[string]float64, k int) float64 {
	if k <= 0 {
		return 0
	}
	if len(items) < k {
		k = len(items)
	}
	rels := make([]float64, k)
	for i := 0; i < k; i++ {
		rels[i] = truth[items[i].ContentID]
	}
	dcg := dcgOf(rels)
	ideal := make([]float64, 0, len(truth))
	for _, r := range truth {
		ideal = append(ideal, r)
	}
	sort.Sort(sort.Reverse(sort.Float64Slice(ideal)))
	if len(ideal) > k {
		ideal = ideal[:k]
	}
	for len(ideal) < k {
		ideal = append(ideal, 0)
	}
	idcg := dcgOf(ideal)
	if idcg == 0 {
		return 0
	}
	return dcg / idcg
}

func mrrAtK(items []recommend.Item, truth map[string]float64, k int) float64 {
	if len(items) < k {
		k = len(items)
	}
	for i := 0; i < k; i++ {
		if truth[items[i].ContentID] > 0 {
			return 1.0 / float64(i+1)
		}
	}
	return 0
}

func dcgOf(rels []float64) float64 {
	sum := 0.0
	for i, r := range rels {
		if r <= 0 {
			continue
		}
		sum += (math.Pow(2, r) - 1) / math.Log2(float64(i+2))
	}
	return sum
}
