package analytics

import (
	"math"
	"testing"
	"time"

	"github.com/DaniellaDance/OyNextKZ/internal/model"
)

func newState() *model.State {
	return &model.State{
		Tenants:     map[string]model.Tenant{"t1": {ID: "t1"}},
		Contents:    map[string]model.Content{},
		Daily:       map[string]model.DailyStat{},
		Experiments: map[string]model.Experiment{},
		ExpBuckets:  map[string]model.ExperimentBucket{},
	}
}

func TestAddVariantStats(t *testing.T) {
	st := newState()
	AddVariantStats(st, "exp1", "control", "u1", VariantDelta{Exposures: 2, Events: 1, Clicks: 1})
	AddVariantStats(st, "exp1", "control", "u2", VariantDelta{Exposures: 1, Reads: 1})
	b := st.ExpBuckets[model.BucketKey("exp1", "control")]
	if b.Exposures != 3 || b.Events != 1 || b.Clicks != 1 || b.Reads != 1 {
		t.Fatalf("bucket = %+v", b)
	}
	if len(b.Subjects) != 2 {
		t.Errorf("subjects = %v, want two", b.Subjects)
	}
	// Empty ids are ignored and must not create a bucket.
	AddVariantStats(st, "", "control", "u1", VariantDelta{Exposures: 1})
	AddVariantStats(st, "exp1", "", "u1", VariantDelta{Exposures: 1})
	if len(st.ExpBuckets) != 1 {
		t.Errorf("buckets = %d, want 1", len(st.ExpBuckets))
	}
}

func TestRangeDefaults(t *testing.T) {
	now := time.Date(2026, 5, 10, 15, 0, 0, 0, time.UTC)
	from, to := Range("", "", now)
	if to != "2026-05-10" {
		t.Errorf("to = %q, want 2026-05-10", to)
	}
	if from != "2026-05-03" {
		t.Errorf("from = %q, want 2026-05-03", from)
	}
	from, to = Range("2026-01-01", "2026-01-31", now)
	if from != "2026-01-01" || to != "2026-01-31" {
		t.Errorf("Range kept values wrong: %q..%q", from, to)
	}
}

func TestBuildOverview(t *testing.T) {
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	day := "2026-05-10"
	prev := "2026-05-09"
	st := newState()
	st.Daily[model.DailyKey("t1", day, "ru")] = model.DailyStat{
		TenantID: "t1", Day: day, Lang: "ru", Events: 10, Views: 6, Reads: 3, Completes: 1, Clicks: 2, Searches: 1,
		Subjects: map[string]bool{"u1": true, "u2": true, "u3": true, "u4": true, "u5": true},
	}
	st.Daily[model.DailyKey("t1", prev, "ru")] = model.DailyStat{
		TenantID: "t1", Day: prev, Lang: "ru", Events: 2, Views: 2,
		Subjects: map[string]bool{"u1": true},
	}
	st.Daily[model.DailyKey("t1", day, "kk")] = model.DailyStat{
		TenantID: "t1", Day: day, Lang: "kk", Events: 5, Views: 4, Reads: 1,
		Subjects: map[string]bool{"u1": true, "u2": true, "u3": true, "u6": true, "u7": true},
	}
	// Another tenant must never leak into the report.
	st.Daily[model.DailyKey("t2", day, "ru")] = model.DailyStat{TenantID: "t2", Day: day, Lang: "ru", Events: 99}
	st.Contents["c1"] = model.Content{ID: "c1", TenantID: "t1", Lang: "ru", Status: model.StatusActive, Views: 10, Reads: 2}
	st.Contents["c2"] = model.Content{ID: "c2", TenantID: "t1", Lang: "ru", Status: model.StatusActive, Views: 1, Reads: 5}
	st.Contents["c3"] = model.Content{ID: "c3", TenantID: "t1", Lang: "ru", Status: model.StatusPending}
	st.Contents["c4"] = model.Content{ID: "c4", TenantID: "t2", Lang: "ru", Status: model.StatusActive, Views: 50}

	rep := BuildOverview(st, "t1", "", "", "", now)

	if rep.From != "2026-05-03" || rep.To != day {
		t.Errorf("range = %q..%q", rep.From, rep.To)
	}
	if rep.Events != 17 {
		t.Errorf("Events = %d, want 17", rep.Events)
	}
	if rep.ByType["view"] != 12 || rep.ByType["read"] != 4 || rep.ByType["search"] != 1 {
		t.Errorf("ByType = %v", rep.ByType)
	}
	if rep.UniqueSubjects != 7 {
		t.Errorf("UniqueSubjects = %d, want 7", rep.UniqueSubjects)
	}
	if rep.ReturningSubjects != 1 {
		t.Errorf("ReturningSubjects = %d, want 1", rep.ReturningSubjects)
	}
	if math.Abs(rep.AvgEventsPerUser-2.43) > 0.001 {
		t.Errorf("AvgEventsPerUser = %v, want 2.43 (17 events / 7 subjects)", rep.AvgEventsPerUser)
	}
	if len(rep.ByLang) != 2 || rep.ByLang[0].Lang != "kk" || rep.ByLang[1].Lang != "ru" {
		t.Fatalf("ByLang = %+v, want sorted kk then ru", rep.ByLang)
	}
	if len(rep.TopContent) != 2 {
		t.Fatalf("TopContent = %+v, want two scored items", rep.TopContent)
	}
	if rep.TopContent[0].ContentID != "c1" {
		t.Errorf("top item = %s, want c1 (10 views + 2 reads outscores c2)", rep.TopContent[0].ContentID)
	}
	if rep.ContentActive != 2 || rep.ContentPending != 1 {
		t.Errorf("active/pending = %d/%d, want 2/1", rep.ContentActive, rep.ContentPending)
	}

	onlyKK := BuildOverview(st, "t1", "", "", "kk", now)
	if onlyKK.Events != 5 {
		t.Errorf("lang=kk Events = %d, want 5", onlyKK.Events)
	}
}

func TestOverviewHidesSmallCohorts(t *testing.T) {
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	st := newState()
	st.Daily[model.DailyKey("t1", "2026-05-10", "ru")] = model.DailyStat{
		TenantID: "t1", Day: "2026-05-10", Lang: "ru", Events: 4,
		Subjects: map[string]bool{"u1": true, "u2": true},
	}
	rep := BuildOverview(st, "t1", "", "", "", now)
	if rep.UniqueSubjects != 0 {
		t.Errorf("UniqueSubjects = %d, want 0 for a two-person cohort", rep.UniqueSubjects)
	}
	if rep.AvgEventsPerUser != 0 {
		t.Errorf("AvgEventsPerUser = %v, want 0", rep.AvgEventsPerUser)
	}
	if len(rep.ByLang) != 1 || rep.ByLang[0].Subjects != 0 {
		t.Errorf("ByLang = %+v, want zero subjects", rep.ByLang)
	}
}

func TestTopContentCappedAndSorted(t *testing.T) {
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	st := newState()
	for i := 0; i < 12; i++ {
		id := "c" + FormatFloat(float64(i))
		st.Contents[id] = model.Content{ID: id, TenantID: "t1", Lang: "ru", Status: model.StatusActive, Views: int64(i + 1)}
	}
	rep := BuildOverview(st, "t1", "", "", "", now)
	if len(rep.TopContent) != 10 {
		t.Fatalf("TopContent length = %d, want 10", len(rep.TopContent))
	}
	if rep.TopContent[0].Views != 12 {
		t.Errorf("first item views = %d, want 12", rep.TopContent[0].Views)
	}
}

func TestExperimentStats(t *testing.T) {
	st := newState()
	exp := model.Experiment{ID: "exp1", TenantID: "t1", Block: "home_top", Variants: []string{"control", "personalized"}, Metric: "ctr", Status: model.ExperimentRunning}
	st.ExpBuckets[model.BucketKey("exp1", "control")] = model.ExperimentBucket{
		ExperimentID: "exp1", Variant: "control", Exposures: 100, Clicks: 10,
		Subjects: map[string]bool{"a": true},
	}
	st.ExpBuckets[model.BucketKey("exp1", "personalized")] = model.ExperimentBucket{
		ExperimentID: "exp1", Variant: "personalized", Exposures: 100, Clicks: 20,
		Subjects: map[string]bool{"b": true, "c": true},
	}

	rep := ExperimentStats(st, exp)
	if len(rep.Variants) != 2 {
		t.Fatalf("Variants = %+v", rep.Variants)
	}
	control, treat := rep.Variants[0], rep.Variants[1]
	if control.CTR != 0.1 || treat.CTR != 0.2 {
		t.Errorf("CTR = %v / %v, want 0.1 / 0.2", control.CTR, treat.CTR)
	}
	if treat.Lift != 1 {
		t.Errorf("Lift = %v, want 1 (100%% lift)", treat.Lift)
	}
	if treat.ZScore <= 0 || treat.PValue >= 0.05 {
		t.Errorf("z = %v, p = %v; want a positive z and a small p", treat.ZScore, treat.PValue)
	}
	if rep.Winner != "personalized" {
		t.Errorf("Winner = %q, want personalized", rep.Winner)
	}
	if rep.Status != model.ExperimentRunning || rep.Block != "home_top" {
		t.Errorf("report header = %+v", rep)
	}
}

func TestExperimentStatsNoExposures(t *testing.T) {
	st := newState()
	exp := model.Experiment{ID: "exp2", TenantID: "t1", Variants: []string{"control", "b"}, Metric: "ctr"}
	rep := ExperimentStats(st, exp)
	for _, v := range rep.Variants {
		if v.CTR != 0 || v.ReadRate != 0 || v.ZScore != 0 {
			t.Errorf("empty variant %q has stats: %+v", v.Variant, v)
		}
		// The control is the baseline, so only other variants get a p-value.
		if v.Variant != "control" && v.PValue != 1 {
			t.Errorf("empty variant %q p-value = %v, want 1", v.Variant, v.PValue)
		}
	}
	if rep.Winner != "" {
		t.Errorf("Winner = %q, want empty", rep.Winner)
	}
}

func TestExperimentsForTenant(t *testing.T) {
	st := newState()
	st.Experiments["b"] = model.Experiment{ID: "b", TenantID: "t1"}
	st.Experiments["a"] = model.Experiment{ID: "a", TenantID: "t1"}
	st.Experiments["x"] = model.Experiment{ID: "x", TenantID: "t2"}
	got := ExperimentsForTenant(st, "t1")
	if len(got) != 2 || got[0].ID != "a" || got[1].ID != "b" {
		t.Fatalf("experiments = %+v, want a then b", got)
	}
}

func TestZTest(t *testing.T) {
	z, p := zTest(10, 100, 10, 100)
	if z != 0 || p != 1 {
		t.Errorf("identical samples gave z=%v p=%v, want 0/1", z, p)
	}
	z, p = zTest(0, 0, 5, 10)
	if z != 0 || p != 1 {
		t.Errorf("empty sample gave z=%v p=%v, want 0/1", z, p)
	}
	if _, p := zTest(20, 100, 10, 100); p >= 0.05 {
		t.Errorf("clear difference gave p=%v, want < 0.05", p)
	}
}
