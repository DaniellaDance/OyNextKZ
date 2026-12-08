// Package analytics aggregates event buckets into reports, including A/B-test
// results with a two-proportion z-test.
package analytics

import (
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/DaniellaDance/OyNextKZ/internal/model"
)

// minCohortSize is the k-anonymity threshold for subject counts in reports.
const minCohortSize = 5

// VariantDelta increments one experiment variant bucket.
type VariantDelta struct {
	Exposures int64
	Events    int64
	Clicks    int64
	Reads     int64
	Completes int64
}

// AddVariantStats records counters for one (experiment, variant) pair.
func AddVariantStats(st *model.State, experimentID, variant, subjectID string, d VariantDelta) {
	if experimentID == "" || variant == "" {
		return
	}
	key := model.BucketKey(experimentID, variant)
	b, ok := st.ExpBuckets[key]
	if !ok {
		b = model.ExperimentBucket{ExperimentID: experimentID, Variant: variant, Subjects: map[string]bool{}}
	}
	if b.Subjects == nil {
		b.Subjects = map[string]bool{}
	}
	b.Exposures += d.Exposures
	b.Events += d.Events
	b.Clicks += d.Clicks
	b.Reads += d.Reads
	b.Completes += d.Completes
	if subjectID != "" {
		b.Subjects[subjectID] = true
	}
	st.ExpBuckets[key] = b
}

// LangStat is a per-language slice of the overview.
type LangStat struct {
	Lang      string `json:"lang"`
	Events    int64  `json:"events"`
	Views     int64  `json:"views"`
	Reads     int64  `json:"reads"`
	Completes int64  `json:"completes"`
	Subjects  int    `json:"subjects"`
}

// ContentStat is a row of the top-content table.
type ContentStat struct {
	ContentID string   `json:"content_id"`
	Title     string   `json:"title"`
	Lang      string   `json:"lang"`
	Topics    []string `json:"topics"`
	Views     int64    `json:"views"`
	Reads     int64    `json:"reads"`
	Completes int64    `json:"completes"`
	Score     float64  `json:"score"`
}

// VariantReport is one variant's outcome.
type VariantReport struct {
	Variant   string  `json:"variant"`
	Exposures int64   `json:"exposures"`
	Events    int64   `json:"events"`
	Clicks    int64   `json:"clicks"`
	Reads     int64   `json:"reads"`
	Completes int64   `json:"completes"`
	Subjects  int     `json:"subjects"`
	CTR       float64 `json:"ctr"`
	ReadRate  float64 `json:"read_rate"`
	Lift      float64 `json:"lift_vs_control"`
	ZScore    float64 `json:"z_score"`
	PValue    float64 `json:"p_value"`
}

// ExperimentReport is the A/B-test view.
type ExperimentReport struct {
	ID       string          `json:"id"`
	Block    string          `json:"block"`
	Metric   string          `json:"metric"`
	Status   string          `json:"status"`
	Variants []VariantReport `json:"variants"`
	Winner   string          `json:"winner,omitempty"`
}

// Overview is the editorial analytics dashboard payload.
type Overview struct {
	TenantID          string             `json:"tenant_id"`
	From              string             `json:"from"`
	To                string             `json:"to"`
	Lang              string             `json:"lang,omitempty"`
	Events            int64              `json:"events"`
	ByType            map[string]int64   `json:"by_type"`
	ByLang            []LangStat         `json:"by_lang"`
	UniqueSubjects    int                `json:"unique_subjects"`
	ReturningSubjects int                `json:"returning_subjects"`
	AvgEventsPerUser  float64            `json:"avg_events_per_subject"`
	TopContent        []ContentStat      `json:"top_content"`
	ContentActive     int                `json:"content_active"`
	ContentPending    int                `json:"content_pending_review"`
	Experiments       []ExperimentReport `json:"experiments"`
}

// Range defaults to the last 7 days when from/to are empty.
func Range(from, to string, now time.Time) (string, string) {
	if to == "" {
		to = now.UTC().Format("2006-01-02")
	}
	if from == "" {
		from = now.UTC().AddDate(0, 0, -7).Format("2006-01-02")
	}
	return from, to
}

// Overview builds the dashboard report for one tenant.
func BuildOverview(st *model.State, tenantID, from, to, lang string, now time.Time) Overview {
	from, to = Range(from, to, now)
	rep := Overview{
		TenantID: tenantID,
		From:     from,
		To:       to,
		Lang:     lang,
		ByType:   map[string]int64{},
	}

	type agg struct {
		lang      string
		events    int64
		views     int64
		reads     int64
		completes int64
	}
	langs := map[string]*agg{}
	// subject -> set of days, to compute unique and returning readers.
	subjectDays := map[string]map[string]bool{}

	for _, d := range st.Daily {
		if d.TenantID != tenantID {
			continue
		}
		if d.Day < from || d.Day > to {
			continue
		}
		if lang != "" && d.Lang != lang {
			continue
		}
		rep.Events += d.Events
		rep.ByType["view"] += d.Views
		rep.ByType["read"] += d.Reads
		rep.ByType["complete"] += d.Completes
		rep.ByType["click"] += d.Clicks
		rep.ByType["search"] += d.Searches
		a := langs[d.Lang]
		if a == nil {
			a = &agg{lang: d.Lang}
			langs[d.Lang] = a
		}
		a.events += d.Events
		a.views += d.Views
		a.reads += d.Reads
		a.completes += d.Completes
		for s := range d.Subjects {
			if subjectDays[s] == nil {
				subjectDays[s] = map[string]bool{}
			}
			subjectDays[s][d.Day] = true
		}
	}

	rep.UniqueSubjects = len(subjectDays)
	if rep.UniqueSubjects < minCohortSize {
		rep.UniqueSubjects = 0
		rep.AvgEventsPerUser = 0
	}
	for _, days := range subjectDays {
		if len(days) > 1 {
			rep.ReturningSubjects++
		}
	}
	if rep.UniqueSubjects > 0 {
		rep.AvgEventsPerUser = math.Round(float64(rep.Events)/float64(rep.UniqueSubjects)*100) / 100
	}

	langList := make([]*agg, 0, len(langs))
	for _, a := range langs {
		langList = append(langList, a)
	}
	sort.Slice(langList, func(i, j int) bool { return langList[i].lang < langList[j].lang })
	for _, a := range langList {
		subj := countLangSubjects(st, tenantID, from, to, a.lang)
		// k-anonymity: hide subject counts for small cohorts.
		if subj < minCohortSize {
			subj = 0
		}
		rep.ByLang = append(rep.ByLang, LangStat{
			Lang:      a.lang,
			Events:    a.events,
			Views:     a.views,
			Reads:     a.reads,
			Completes: a.completes,
			Subjects:  subj,
		})
	}

	top := make([]ContentStat, 0, len(st.Contents))
	pending := 0
	active := 0
	for _, c := range st.Contents {
		if c.TenantID != tenantID {
			continue
		}
		switch c.Status {
		case model.StatusPending:
			pending++
		case model.StatusActive:
			active++
		}
		if lang != "" && c.Lang != lang {
			continue
		}
		score := float64(c.Views) + 1.5*float64(c.Reads) + 2*float64(c.Completes) + 0.5*float64(c.Clicks)
		if score == 0 {
			continue
		}
		top = append(top, ContentStat{
			ContentID: c.ID,
			Title:     c.Title,
			Lang:      c.Lang,
			Topics:    c.Topics,
			Views:     c.Views,
			Reads:     c.Reads,
			Completes: c.Completes,
			Score:     math.Round(score*10) / 10,
		})
	}
	sort.Slice(top, func(i, j int) bool {
		if top[i].Score != top[j].Score {
			return top[i].Score > top[j].Score
		}
		return top[i].ContentID < top[j].ContentID
	})
	if len(top) > 10 {
		top = top[:10]
	}
	rep.TopContent = top
	rep.ContentActive = active
	rep.ContentPending = pending

	for _, exp := range st.Experiments {
		if exp.TenantID != tenantID {
			continue
		}
		rep.Experiments = append(rep.Experiments, ExperimentStats(st, exp))
	}
	sort.Slice(rep.Experiments, func(i, j int) bool { return rep.Experiments[i].ID < rep.Experiments[j].ID })
	return rep
}

func countLangSubjects(st *model.State, tenantID, from, to, lang string) int {
	subjects := map[string]bool{}
	for _, d := range st.Daily {
		if d.TenantID != tenantID || d.Lang != lang || d.Day < from || d.Day > to {
			continue
		}
		for s := range d.Subjects {
			subjects[s] = true
		}
	}
	return len(subjects)
}

// ExperimentsForTenant lists experiments (used for validation/reporting).
func ExperimentsForTenant(st *model.State, tenantID string) []model.Experiment {
	out := make([]model.Experiment, 0, len(st.Experiments))
	for _, e := range st.Experiments {
		if e.TenantID == tenantID {
			out = append(out, e)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// ExperimentStats builds the report for one experiment.
func ExperimentStats(st *model.State, exp model.Experiment) ExperimentReport {
	rep := ExperimentReport{ID: exp.ID, Block: exp.Block, Metric: exp.Metric, Status: exp.Status}
	variants := append([]string(nil), exp.Variants...)
	if len(variants) == 0 {
		for k := range st.ExpBuckets {
			if strings.HasPrefix(k, exp.ID+"|") {
				variants = append(variants, strings.TrimPrefix(k, exp.ID+"|"))
			}
		}
		sort.Strings(variants)
	}
	var control *VariantReport
	for _, v := range variants {
		b := st.ExpBuckets[model.BucketKey(exp.ID, v)]
		vr := VariantReport{
			Variant:   v,
			Exposures: b.Exposures,
			Events:    b.Events,
			Clicks:    b.Clicks,
			Reads:     b.Reads,
			Completes: b.Completes,
			Subjects:  len(b.Subjects),
		}
		if b.Exposures > 0 {
			vr.CTR = round4(float64(b.Clicks) / float64(b.Exposures))
			vr.ReadRate = round4(float64(b.Reads) / float64(b.Exposures))
		}
		rep.Variants = append(rep.Variants, vr)
	}
	// Control is the variant literally named "control", else the first one.
	controlIdx := 0
	for i, v := range rep.Variants {
		if v.Variant == "control" {
			controlIdx = i
			break
		}
	}
	control = &rep.Variants[controlIdx]
	for i := range rep.Variants {
		vr := &rep.Variants[i]
		if vr.Variant == control.Variant {
			continue
		}
		base, treat := metricRates(rep.Metric, *control), metricRates(rep.Metric, *vr)
		if base.rate > 0 {
			vr.Lift = round4((treat.rate - base.rate) / base.rate)
		}
		vr.ZScore, vr.PValue = zTest(treat.successes, treat.total, base.successes, base.total)
	}
	// Winner: highest metric rate among variants with >= 100 exposures.
	bestRate := -1.0
	for _, v := range rep.Variants {
		if v.Exposures < 100 {
			continue
		}
		r := metricRates(rep.Metric, v).rate
		if r > bestRate {
			bestRate = r
			rep.Winner = v.Variant
		}
	}
	return rep
}

type rate struct {
	successes float64
	total     float64
	rate      float64
}

func metricRates(metric string, v VariantReport) rate {
	r := rate{total: float64(v.Exposures)}
	switch strings.ToLower(metric) {
	case "read_rate", "read":
		r.successes = float64(v.Reads)
	case "completion", "complete_rate":
		r.successes = float64(v.Completes)
	default: // ctr
		r.successes = float64(v.Clicks)
	}
	if r.total > 0 {
		r.rate = r.successes / r.total
	}
	return r
}

// zTest compares two proportions and returns the z statistic and two-sided
// p-value. Returns zeros when a sample is empty.
func zTest(s1, n1, s2, n2 float64) (float64, float64) {
	if n1 == 0 || n2 == 0 {
		return 0, 1
	}
	p1, p2 := s1/n1, s2/n2
	p := (s1 + s2) / (n1 + n2)
	variance := p * (1 - p) * (1/n1 + 1/n2)
	if variance <= 0 {
		return 0, 1
	}
	z := (p1 - p2) / math.Sqrt(variance)
	pValue := math.Erfc(math.Abs(z) / math.Sqrt2)
	return round4(z), round4(pValue)
}

func round4(v float64) float64 { return math.Round(v*10000) / 10000 }

// FormatFloat is a tiny helper used by docs/tests for deterministic output.
func FormatFloat(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
