// Package api exposes the HTTP surface: event collection, recommendations,
// content ingestion and review, editorial rules, analytics, experiments and
// privacy controls.
package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/DaniellaDance/OyNextKZ/internal/auth"
	"github.com/DaniellaDance/OyNextKZ/internal/model"
	"github.com/DaniellaDance/OyNextKZ/internal/profile"
	"github.com/DaniellaDance/OyNextKZ/internal/recommend"
	"github.com/DaniellaDance/OyNextKZ/internal/speech"
)

type consentRequest struct {
	SubjectID       string `json:"subject_id"`
	Granted         bool   `json:"granted"`
	Personalization bool   `json:"personalization"`
}

func (s *Server) handleConsentGet(w http.ResponseWriter, r *http.Request, p auth.Principal) {
	subjectID := strings.TrimSpace(r.URL.Query().Get("subject_id"))
	if subjectID == "" {
		writeErr(w, errBadRequest("subject_id is required"))
		return
	}
	key := model.SubjectKey(p.TenantID, subjectID)
	var consent model.Consent
	var hasConsent bool
	var hasProfile bool
	var eventCount int64
	_ = s.st.Read(func(st *model.State) error {
		consent, hasConsent = st.Consents[key]
		if prof, ok := st.Profiles[key]; ok {
			hasProfile = true
			eventCount = prof.EventCount
		}
		return nil
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"subject_id":      subjectID,
		"granted":         hasConsent && consent.Granted,
		"personalization": hasConsent && consent.Personalization,
		"has_profile":     hasProfile,
		"profile_events":  eventCount,
		"updated_at":      consent.UpdatedAt,
	})
}

func (s *Server) handleConsentSet(w http.ResponseWriter, r *http.Request, p auth.Principal) {
	var req consentRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeErr(w, err)
		return
	}
	if strings.TrimSpace(req.SubjectID) == "" {
		writeErr(w, errBadRequest("subject_id is required"))
		return
	}
	consent := model.Consent{
		TenantID:        p.TenantID,
		SubjectID:       req.SubjectID,
		Granted:         req.Granted,
		Personalization: req.Granted && req.Personalization,
		UpdatedAt:       s.now(),
	}
	err := s.st.Update(func(st *model.State) error {
		st.Consents[model.SubjectKey(p.TenantID, req.SubjectID)] = consent
		// Withdrawal of personalisation must stop personalisation immediately.
		if !consent.Personalization {
			delete(st.Profiles, model.SubjectKey(p.TenantID, req.SubjectID))
		}
		return nil
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"consent": consent})
}

type deleteRequest struct {
	SubjectID string `json:"subject_id"`
}

func (s *Server) handlePrivacyDelete(w http.ResponseWriter, r *http.Request, p auth.Principal) {
	var req deleteRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeErr(w, err)
		return
	}
	if strings.TrimSpace(req.SubjectID) == "" {
		writeErr(w, errBadRequest("subject_id is required"))
		return
	}
	var profiles, consents, scrubbed int
	err := s.st.Update(func(st *model.State) error {
		if profile.Delete(st, p.TenantID, req.SubjectID) {
			profiles++
		}
		consentKey := model.SubjectKey(p.TenantID, req.SubjectID)
		if _, ok := st.Consents[consentKey]; ok {
			delete(st.Consents, consentKey)
			consents++
		}
		if _, ok := st.Users[consentKey]; ok {
			delete(st.Users, consentKey)
		}
		for key, daily := range st.Daily {
			if daily.TenantID != p.TenantID {
				continue
			}
			if daily.Subjects[req.SubjectID] {
				delete(daily.Subjects, req.SubjectID)
				st.Daily[key] = daily
				scrubbed++
			}
		}
		for key, bucket := range st.ExpBuckets {
			// Only scrub buckets belonging to the caller's tenant: an
			// experiment's tenant is recorded on the Experiment record, and
			// ExpBucket has no tenant field of its own.
			exp, ok := st.Experiments[bucket.ExperimentID]
			if !ok || exp.TenantID != p.TenantID {
				continue
			}
			if bucket.Subjects[req.SubjectID] {
				delete(bucket.Subjects, req.SubjectID)
				st.ExpBuckets[key] = bucket
			}
		}
		return nil
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	s.logger.Info("privacy delete", "tenant", p.TenantID, "subject", req.SubjectID, "profiles", profiles, "consents", consents, "scrubbed", scrubbed)
	writeJSON(w, http.StatusOK, map[string]any{
		"subject_id":              req.SubjectID,
		"deleted_profiles":        profiles,
		"deleted_consents":        consents,
		"scrubbed_analytics_refs": scrubbed,
	})
}

type linkRequest struct {
	AnonymousID string `json:"anonymous_id"`
	UserID      string `json:"user_id"`
}

func (s *Server) handleIdentityLink(w http.ResponseWriter, r *http.Request, p auth.Principal) {
	var req linkRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeErr(w, err)
		return
	}
	if req.AnonymousID == "" || req.UserID == "" {
		writeErr(w, errBadRequest("anonymous_id and user_id are required"))
		return
	}
	var merged bool
	var prof model.Profile
	err := s.st.Update(func(st *model.State) error {
		var ok bool
		prof, ok = profile.Merge(st, p.TenantID, req.AnonymousID, req.UserID)
		merged = ok
		return nil
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"merged": merged, "profile": prof})
}
