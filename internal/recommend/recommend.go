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
	Title     string   `json:"title"`
	Type      string   `json:"type"`
	Lang      string   `json:"lang"`
	Topics    []string `json:"topics"`
	URL       string   `json:"url"`
	Score     float64  `json:"score"`
	Reason    string   `json:"reason"`
	Source    string   `json:"source"`
}

// Response is the API payload.
type Response struct {
	Items        []Item  `json:"items"`
	Block        string  `json:"block"`
	Lang         string  `json:"lang"`
	ExperimentID string  `json:"experiment_id,omitempty"`
	Variant      string  `json:"variant,omitempty"`
	Personalized bool    `json:"personalized"`
	Fallback     bool    `json:"fallback"`
	ModelUsed    bool    `json:"model_used"`
	ModelName    string  `json:"model_name,omitempty"`
	TookMs       float64 `json:"took_ms"`
}

// Sources reported per item.
const (
	SourcePersonalized = "personalized"
	SourceBaseline     = "baseline"
	SourceFallback     = "fallback"
	SourceSearch       = "search"
)

type rules struct {
	exclude    map[string]bool
	promote    map[string]float64
	topicLimit map[string]int
}

type candidate struct {
	content model.Content
	base    float64
	score   float64
	reason  string
	feat    inference.Input
}

// Generate builds the recommendation response. It is pure: it only reads state.
func Generate(ctx context.Context, st *model.State, req Request, now time.Time, opts Options) Response {
	start := now
	resp := Response{Block: req.Block, Items: []Item{}}
	if resp.Block == "" {
		resp.Block = "home_top"
	}
	limit := req.Limit
	if limit <= 0 {
		limit = DefaultLimit
	}
	if limit > MaxLimit {
		limit = MaxLimit
	}

	lang := normalizeLang(req.Lang)
	subjectKey := model.SubjectKey(req.TenantID, req.SubjectID)
	prof, hasProfile := st.Profiles[subjectKey]
	consent := st.Consents[subjectKey]
	personalized := hasProfile && prof.EventCount > 0 && consent.Granted && consent.Personalization
	if lang == "" {
		switch {
		case personalized && model.ValidLang(prof.Lang):
			lang = prof.Lang
		case hasProfile && model.ValidLang(prof.Lang):
			lang = prof.Lang
		default:
			if t, ok := st.Tenants[req.TenantID]; ok && len(t.Languages) > 0 {
				lang = normalizeLang(t.Languages[0])
			}
		}
	}
	if lang == "" {
		lang = "ru"
	}
	resp.Lang = lang

	exp, variant := pickExperiment(st, req, now)
	if exp != nil {
		resp.ExperimentID = exp.ID
		resp.Variant = variant
		if variant != "personalized" {
			personalized = false
		}
	}
	resp.Personalized = personalized

	rs := collectRules(st, req.TenantID, now)
	excluded := map[string]bool{}
	for _, id := range req.ExcludeIDs {
		excluded[id] = true
	}
	seen := map[string]bool{}
	if personalized {
		for i, id := range prof.Recent {
			if i >= 10 {
				break
			}
			seen[id] = true
		}
	}

	var maxPop float64
	for _, c := range st.Contents {
		if !eligible(c, req.TenantID, excluded, rs, now) {
			continue
		}
		if p := popularity(c); p > maxPop {
			maxPop = p
		}
	}

	candidates := make([]candidate, 0, len(st.Contents))
	for _, c := range st.Contents {
		if !eligible(c, req.TenantID, excluded, rs, now) {
			continue
		}
		fresh := freshness(c.PublishedAt, now)
		pop := 0.0
		if maxPop > 0 {
			pop = popularity(c) / maxPop
		}
		langBonus := -0.20
		if c.Lang == lang {
			langBonus = 0.30
		}
		rel := 0.0
		if personalized {
			rel = relevance(prof, c)
		}
		base := 0.0
		if personalized {
			base = 0.35*fresh + 0.25*pop + 0.40*rel + langBonus
		} else {
			base = 0.60*fresh + 0.40*pop + langBonus
		}
		// Cold-start exploration: gently boost items with little engagement so
		// new content gets a chance to be seen (UCB-style bonus, kept small so
		// it never overrides editorial rules or personalisation).
		base += 0.03 * (1 - pop)
		promoted := false
		if _, ok := rs.promote[c.ID]; ok {
			promoted = true
		}
		reason := explain(c, prof, personalized, lang)
		if promoted {
			reason = promotedReason(lang)
		}
		candidates = append(candidates, candidate{
			content: c,
			base:    base,
			score:   base,
			reason:  reason,
			feat:    inference.Build(&prof, c, lang, fresh, pop, rel, promoted, seen[c.ID], now),
		})
	}

	// Optional model re-ranking (ONNX in-process).
	if opts.Scorer != nil && len(candidates) > 0 {
		batch := make([][]float32, len(candidates))
		for i := range candidates {
			batch[i] = candidates[i].feat.Vector()
		}
		if scores, err := opts.Scorer.Score(ctx, batch); err == nil && len(scores) == len(candidates) {
			weight := opts.ModelWeight
			if weight <= 0 || weight > 1 {
				weight = 0.4
			}
			for i := range candidates {
				candidates[i].score = (1-weight)*candidates[i].base + weight*scores[i]
			}
			resp.ModelUsed = true
			resp.ModelName = opts.Scorer.Name()
		}
	}

	// Editorial rules are applied last so they always win over the model.
	for i := range candidates {
		c := &candidates[i]
		if w, ok := rs.promote[c.content.ID]; ok {
			c.score += w
		}
		if seen[c.content.ID] {
			c.score -= 0.50
		}
	}

	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].score != candidates[j].score {
			return candidates[i].score > candidates[j].score
		}
		if !candidates[i].content.PublishedAt.Equal(candidates[j].content.PublishedAt) {
			return candidates[i].content.PublishedAt.After(candidates[j].content.PublishedAt)
		}
		return candidates[i].content.ID < candidates[j].content.ID
	})

	selected := pickDiverse(candidates, rs, limit)
	for _, cand := range selected {
		source := SourceBaseline
		if personalized {
			source = SourcePersonalized
		}
		resp.Items = append(resp.Items, Item{
			ContentID: cand.content.ID,
			Title:     cand.content.Title,
			Type:      cand.content.Type,
			Lang:      cand.content.Lang,
			Topics:    cand.content.Topics,
			URL:       cand.content.URL,
			Score:     math.Round(cand.score*1000) / 1000,
			Reason:    cand.reason,
			Source:    source,
		})
	}

	if len(resp.Items) == 0 {
		resp.Fallback = true
		for _, cand := range fallback(st, req.TenantID, excluded, limit, now) {
			resp.Items = append(resp.Items, Item{
				ContentID: cand.content.ID,
				Title:     cand.content.Title,
				Type:      cand.content.Type,
				Lang:      cand.content.Lang,
				Topics:    cand.content.Topics,
				URL:       cand.content.URL,
				Score:     math.Round(cand.score*1000) / 1000,
				Reason:    fallbackReason(lang),
				Source:    SourceFallback,
			})
		}
	}
	resp.TookMs = float64(time.Since(start).Microseconds()) / 1000.0
	if resp.TookMs < 0 {
		resp.TookMs = 0
	}
	return resp
}

// Search finds content items matching a free-text query (used by the spoken
// request flow and the search box). It is independent of the user profile.
func Search(st *model.State, tenantID, query, lang string, limit int) []Item {
	lang = normalizeLang(lang)
	qTokens := content.Tokens(query)
	if limit <= 0 {
		limit = DefaultLimit
	}
	if limit > MaxLimit {
		limit = MaxLimit
	}
	type scored struct {
		c     model.Content
		score float64
	}
	out := make([]scored, 0, len(st.Contents))
	for _, c := range st.Contents {
		if c.TenantID != tenantID || c.Status != model.StatusActive {
			continue
		}
		cTokens := content.Tokens(c.Title + " " + c.Summary + " " + strings.Join(c.Topics, " "))
		overlap := 0
		for _, qt := range qTokens {
			if content.Matches(cTokens, qt) {
				overlap++
			}
		}
		if len(qTokens) > 0 && overlap == 0 {
			continue
		}
		norm := 0.0
		if len(qTokens) > 0 {
			norm = float64(overlap) / float64(len(qTokens))
		}
		score := norm + 0.15*freshness(c.PublishedAt, time.Now())
		if lang != "" && c.Lang == lang {
			score += 0.30
		}
		for _, t := range c.Topics {
			for _, qt := range qTokens {
				if content.Matches([]string{t}, qt) {
					score += 0.15
				}
			}
		}
		out = append(out, scored{c: c, score: score})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].score != out[j].score {
			return out[i].score > out[j].score
		}
		return out[i].c.PublishedAt.After(out[j].c.PublishedAt)
	})
	if len(out) > limit {
		out = out[:limit]
	}
	items := make([]Item, 0, len(out))
	for _, s := range out {
		items = append(items, Item{
			ContentID: s.c.ID,
			Title:     s.c.Title,
			Type:      s.c.Type,
			Lang:      s.c.Lang,
			Topics:    s.c.Topics,
			URL:       s.c.URL,
			Score:     math.Round(s.score*1000) / 1000,
			Reason:    fmt.Sprintf(tr("query", reasonLang(lang)), truncate(query, 40)),
			Source:    SourceSearch,
		})
	}
	return items
}

func eligible(c model.Content, tenantID string, excluded map[string]bool, rs rules, now time.Time) bool {
	if c.TenantID != tenantID || c.Status != model.StatusActive {
		return false
	}
	if c.PublishedAt.After(now) {
		return false
	}
	if excluded[c.ID] || rs.exclude[c.ID] {
		return false
	}
	return true
}

func pickDiverse(cands []candidate, rs rules, limit int) []candidate {
	out := make([]candidate, 0, limit)
	topicCount := map[string]int{}
	taken := map[string]bool{}
	for _, c := range cands {
		if len(out) >= limit {
			break
		}
		blocked := false
		for _, t := range c.content.Topics {
			cap := maxPerTopic
			if custom, ok := rs.topicLimit[strings.ToLower(t)]; ok && custom < cap {
				cap = custom
			}
			if topicCount[strings.ToLower(t)] >= cap {
				blocked = true
			}
		}
		if blocked {
			continue
		}
		out = append(out, c)
		taken[c.content.ID] = true
		for _, t := range c.content.Topics {
			topicCount[strings.ToLower(t)]++
		}
	}
	for _, c := range cands {
		if len(out) >= limit {
			break
		}
		if taken[c.content.ID] {
			continue
		}
		out = append(out, c)
	}
	return out
}

func fallback(st *model.State, tenantID string, excluded map[string]bool, limit int, now time.Time) []candidate {
	rs := rules{exclude: map[string]bool{}, promote: map[string]float64{}, topicLimit: map[string]int{}}
	var maxPop float64
	for _, c := range st.Contents {
		if eligible(c, tenantID, excluded, rs, now) {
			if p := popularity(c); p > maxPop {
				maxPop = p
			}
		}
	}
	out := make([]candidate, 0, limit)
	for _, c := range st.Contents {
		if !eligible(c, tenantID, excluded, rs, now) {
			continue
		}
		pop := 0.0
		if maxPop > 0 {
			pop = popularity(c) / maxPop
		}
		out = append(out, candidate{
			content: c,
			score:   0.6*freshness(c.PublishedAt, now) + 0.4*pop,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].score != out[j].score {
			return out[i].score > out[j].score
		}
		return out[i].content.PublishedAt.After(out[j].content.PublishedAt)
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

func collectRules(st *model.State, tenantID string, now time.Time) rules {
	rs := rules{
		exclude:    map[string]bool{},
		promote:    map[string]float64{},
		topicLimit: map[string]int{},
	}
	for _, r := range st.Rules {
		if r.TenantID != tenantID || !r.Active {
			continue
		}
		if r.ActiveFrom != nil && now.Before(*r.ActiveFrom) {
			continue
		}
		if r.ActiveTo != nil && now.After(*r.ActiveTo) {
			continue
		}
		switch r.Kind {
		case model.RuleExclude:
			if r.ContentID != "" {
				rs.exclude[r.ContentID] = true
			}
		case model.RulePromote:
			if r.ContentID != "" {
				rs.promote[r.ContentID] = r.Weight
			}
		case model.RuleTopicLimit:
			if r.Topic != "" && r.Limit > 0 {
				rs.topicLimit[strings.ToLower(r.Topic)] = r.Limit
			}
		}
	}
	return rs
}

func pickExperiment(st *model.State, req Request, now time.Time) (*model.Experiment, string) {
	block := req.Block
	if block == "" {
		block = "home_top"
	}
	ids := make([]string, 0, len(st.Experiments))
	for id, e := range st.Experiments {
		if e.TenantID != req.TenantID || e.Status != model.ExperimentRunning || e.Block != block {
			continue
		}
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return nil, ""
	}
	sort.Strings(ids)
	exp := st.Experiments[ids[0]]
	subject := req.SubjectID
	if subject == "" {
		subject = req.SessionID
	}
	if subject == "" {
		subject = "anonymous"
	}
	return &exp, abtest.Assign(subject, exp.ID, exp.Variants, exp.Split)
}

func popularity(c model.Content) float64 {
	return float64(c.Views) + 3*float64(c.Reads) + 5*float64(c.Completes) + 0.5*float64(c.Clicks)
}

func freshness(published, now time.Time) float64 {
	if published.IsZero() {
		return 0.3
	}
	age := now.Sub(published).Hours()
	if age < 0 {
		age = 0
	}
	return math.Exp(-age / (24 * 7))
}

func relevance(p model.Profile, c model.Content) float64 {
	sum := 0.0
	for _, t := range c.Topics {
		sum += p.TopicAffinity[t]
	}
	sum += 0.2 * p.TypeAffinity[c.Type]
	sum += 0.3 * p.ContentAffinity[c.ID]
	return math.Min(1, sum)
}

func normalizeLang(lang string) string {
	l := strings.ToLower(strings.TrimSpace(lang))
	switch l {
	case "kk", "kz", "kaz", "kazakh", "қазақ", "qazaq":
		return "kk"
	case "ru", "rus", "russian":
		return "ru"
	case "en", "eng", "english":
		return "en"
	}
	return l
}

var reasons = map[string]map[string]string{
	"topic": {
		"kk": "Сіз «%s» тақырыбындағы материалдарды жиі оқисыз",
		"ru": "Вы часто читаете материалы по теме «%s»",
		"en": "You often read about %s",
	},
	"type": {
		"kk": "Сіз %s форматтағы материалдарды ұнатасыз",
		"ru": "Вам нравится формат «%s»",
		"en": "You like %s content",
	},
	"popular": {
		"kk": "Оқырмандар арасында танымал",
		"ru": "Популярно среди читателей издания",
		"en": "Popular with readers of this outlet",
	},
	"fresh": {
		"kk": "Жаңа материал, сіздің тіліңізде",
		"ru": "Свежий материал на вашем языке",
		"en": "Fresh content in your language",
	},
	"promoted": {
		"kk": "Редакция ұсынған материал",
		"ru": "Материал продвигается редакцией",
		"en": "Promoted by the editorial team",
	},
	"fallback": {
		"kk": "Танымал және жаңа материалдар",
		"ru": "Популярное и свежее — резервная подборка",
		"en": "Popular and fresh — fallback assortment",
	},
	"query": {
		"kk": "Сұранысыңызға сәйкес: «%s»",
		"ru": "Совпадение с запросом: «%s»",
		"en": "Matches your query: “%s”",
	},
}

var topicLabels = map[string]map[string]string{
	"politics":    {"kk": "саясат", "ru": "политика", "en": "politics"},
	"economy":     {"kk": "экономика", "ru": "экономика", "en": "economy"},
	"sport":       {"kk": "спорт", "ru": "спорт", "en": "sport"},
	"culture":     {"kk": "мәдениет", "ru": "культура", "en": "culture"},
	"technology":  {"kk": "технология", "ru": "технологии", "en": "technology"},
	"health":      {"kk": "денсаулық", "ru": "здоровье", "en": "health"},
	"education":   {"kk": "білім", "ru": "образование", "en": "education"},
	"society":     {"kk": "қоғам", "ru": "общество", "en": "society"},
	"environment": {"kk": "экология", "ru": "экология", "en": "environment"},
}

var typeLabels = map[string]map[string]string{
	model.ContentArticle: {"kk": "мақала", "ru": "статьи", "en": "articles"},
	model.ContentVideo:   {"kk": "бейне", "ru": "видео", "en": "videos"},
	model.ContentAudio:   {"kk": "аудио", "ru": "аудио", "en": "audio"},
}

func explain(c model.Content, p model.Profile, personalized bool, lang string) string {
	lang = reasonLang(lang)
	if !personalized {
		if c.Lang == lang {
			return tr("fresh", lang)
		}
		return tr("popular", lang)
	}
	bestTopic, bestValue := "", 0.0
	for _, t := range c.Topics {
		if v := p.TopicAffinity[t]; v > bestValue {
			bestTopic, bestValue = t, v
		}
	}
	if bestTopic != "" && bestValue >= 0.05 {
		return fmt.Sprintf(tr("topic", lang), topicLabel(bestTopic, lang))
	}
	if v := p.TypeAffinity[c.Type]; v >= 0.2 {
		return fmt.Sprintf(tr("type", lang), typeLabel(c.Type, lang))
	}
	return tr("popular", lang)
}

func promotedReason(lang string) string { return tr("promoted", reasonLang(lang)) }
func fallbackReason(lang string) string { return tr("fallback", reasonLang(lang)) }

func reasonLang(lang string) string {
	if model.ValidLang(lang) {
		return lang
	}
	return "ru"
}

func tr(key, lang string) string {
	if byLang, ok := reasons[key]; ok {
		if s, ok := byLang[lang]; ok {
			return s
		}
		if s, ok := byLang["ru"]; ok {
			return s
		}
	}
	return key
}

func topicLabel(topic, lang string) string {
	if byLang, ok := topicLabels[strings.ToLower(topic)]; ok {
		if s, ok := byLang[lang]; ok {
			return s
		}
	}
	return topic
}

func typeLabel(t, lang string) string {
	if byLang, ok := typeLabels[t]; ok {
		if s, ok := byLang[lang]; ok {
			return s
		}
	}
	return t
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
