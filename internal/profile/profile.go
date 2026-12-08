// Package profile maintains the aggregated behavioural digest of a subject and
// merges anonymous sessions into authorised profiles.
package profile

import (
	"math"

	"github.com/DaniellaDance/OyNextKZ/internal/model"
)

// eventWeights drive how strongly an event type shapes affinity.
var eventWeights = map[string]float64{
	model.EventView:     0.10,
	model.EventRead:     0.60,
	model.EventComplete: 1.00,
	model.EventClick:    0.30,
	model.EventSearch:   0.20,
}

const (
	// decay shrinks old affinities so the profile follows changing interests.
	decay = 0.98
	// maxRecent bounds the "already seen" list inside the profile.
	maxRecent = 20
)

// Apply folds one event into the subject profile. Only aggregated, non-sensitive
// signals are stored (topics, content types, recent item ids).
func Apply(st *model.State, ev model.Event, c *model.Content) {
	key := model.SubjectKey(ev.TenantID, ev.SubjectID)
	p, ok := st.Profiles[key]
	if !ok {
		p = model.Profile{
			TenantID:        ev.TenantID,
			SubjectID:       ev.SubjectID,
			TopicAffinity:   map[string]float64{},
			TypeAffinity:    map[string]float64{},
			ContentAffinity: map[string]float64{},
		}
	}
	if p.TopicAffinity == nil {
		p.TopicAffinity = map[string]float64{}
	}
	if p.TypeAffinity == nil {
		p.TypeAffinity = map[string]float64{}
	}
	if p.ContentAffinity == nil {
		p.ContentAffinity = map[string]float64{}
	}

	w := eventWeights[ev.Type]
	if w == 0 {
		w = 0.10
	}
	// Dwell time strengthens "read" events up to 2x.
	if ev.Type == model.EventRead && ev.Value > 0 {
		w *= math.Min(2, 0.5+ev.Value/120)
	}

	for t := range p.TopicAffinity {
		p.TopicAffinity[t] *= decay
	}
	if c != nil {
		for _, t := range c.Topics {
			p.TopicAffinity[t] = clamp(p.TopicAffinity[t]+w*0.6, 0, 1)
		}
		p.TypeAffinity[c.Type] = clamp(p.TypeAffinity[c.Type]+w*0.5, 0, 1)
		p.ContentAffinity[c.ID] = clamp(p.ContentAffinity[c.ID]+w*0.8, 0, 1)
		p.Recent = appendRecent(p.Recent, c.ID)
	}

	p.EventCount++
	if model.ValidLang(ev.Lang) {
		p.Lang = ev.Lang
	}
	p.UpdatedAt = ev.Timestamp
	st.Profiles[key] = p
}

// Merge folds the anonymous profile into the authorised one and removes the
// anonymous record (session stitching on login).
func Merge(st *model.State, tenantID, anonymousID, userID string) (model.Profile, bool) {
	if anonymousID == "" || userID == "" || anonymousID == userID {
		return model.Profile{}, false
	}
	anonKey := model.SubjectKey(tenantID, anonymousID)
	userKey := model.SubjectKey(tenantID, userID)
	anon, ok := st.Profiles[anonKey]
	if !ok {
		return st.Profiles[userKey], false
	}
	merged, ok := st.Profiles[userKey]
	if !ok {
		merged = model.Profile{
			TenantID:        tenantID,
			SubjectID:       userID,
			TopicAffinity:   map[string]float64{},
			TypeAffinity:    map[string]float64{},
			ContentAffinity: map[string]float64{},
		}
	}
	if merged.TopicAffinity == nil {
		merged.TopicAffinity = map[string]float64{}
	}
	if merged.TypeAffinity == nil {
		merged.TypeAffinity = map[string]float64{}
	}
	if merged.ContentAffinity == nil {
		merged.ContentAffinity = map[string]float64{}
	}
	for t, v := range anon.TopicAffinity {
		merged.TopicAffinity[t] = clamp(merged.TopicAffinity[t]+v, 0, 1)
	}
	for t, v := range anon.TypeAffinity {
		merged.TypeAffinity[t] = clamp(merged.TypeAffinity[t]+v, 0, 1)
	}
	for t, v := range anon.ContentAffinity {
		merged.ContentAffinity[t] = clamp(merged.ContentAffinity[t]+v, 0, 1)
	}
	for _, id := range anon.Recent {
		merged.Recent = appendRecent(merged.Recent, id)
	}
	merged.EventCount += anon.EventCount
	if merged.Lang == "" {
		merged.Lang = anon.Lang
	}
	if anon.UpdatedAt.After(merged.UpdatedAt) {
		merged.UpdatedAt = anon.UpdatedAt
	}
	st.Profiles[userKey] = merged
	delete(st.Profiles, anonKey)

	// The anonymous consent is not transferable: consent must be re-granted by
	// the authenticated user. Drop the anonymous record to avoid stale state.
	delete(st.Consents, anonKey)
	return merged, true
}

// Delete removes the profile (right to erasure) and reports whether it existed.
func Delete(st *model.State, tenantID, subjectID string) bool {
	key := model.SubjectKey(tenantID, subjectID)
	if _, ok := st.Profiles[key]; !ok {
		return false
	}
	delete(st.Profiles, key)
	return true
}

func appendRecent(recent []string, id string) []string {
	out := make([]string, 0, len(recent)+1)
	for _, v := range recent {
		if v != id {
			out = append(out, v)
		}
	}
	out = append(out, id)
	if len(out) > maxRecent {
		out = out[len(out)-maxRecent:]
	}
	return out
}

func clamp(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
