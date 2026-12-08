// Package api exposes the HTTP surface: event collection, recommendations,
// content ingestion and review, editorial rules, analytics, experiments and
// privacy controls.
package api

import (
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/DaniellaDance/OyNextKZ/internal/auth"
	"github.com/DaniellaDance/OyNextKZ/internal/content"
	"github.com/DaniellaDance/OyNextKZ/internal/model"
)

type ingestRequest struct {
	ID          string `json:"id"`
	Type        string `json:"type"`
	Title       string `json:"title"`
	Body        string `json:"body"`
	URL         string `json:"url"`
	Lang        string `json:"lang"`
	PublishedAt string `json:"published_at"`
}

func (s *Server) handleContentIngest(w http.ResponseWriter, r *http.Request, p auth.Principal) {
	var req ingestRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeErr(w, err)
		return
	}
	if strings.TrimSpace(req.Title) == "" {
		writeErr(w, errBadRequest("title is required"))
		return
	}
	if req.Type == "" {
		req.Type = model.ContentArticle
	}
	switch req.Type {
	case model.ContentArticle, model.ContentVideo, model.ContentAudio:
	default:
		writeErr(w, errBadRequest("type must be article, video or audio"))
		return
	}
	published, err := parseTime(req.PublishedAt)
	if err != nil {
		writeErr(w, errBadRequest("published_at: "+err.Error()))
		return
	}
	now := s.now()
	if published.IsZero() {
		published = now
	}
	if strings.TrimSpace(req.Lang) != "" && !model.ValidLang(strings.ToLower(req.Lang)) {
		writeErr(w, errBadRequest("lang must be kk, ru or en"))
		return
	}
	analysis := content.Analyze(req.Title, req.Body, req.Lang)
	if !model.ValidLang(analysis.Lang) {
		analysis.Lang = "ru"
	}
	item := model.Content{
		ID:          firstNonEmpty(req.ID, newID("cnt_")),
		TenantID:    p.TenantID,
		Type:        req.Type,
		Title:       strings.TrimSpace(req.Title),
		Body:        req.Body,
		URL:         req.URL,
		Lang:        analysis.Lang,
		Topics:      analysis.Topics,
		Tags:        analysis.Tags,
		Summary:     analysis.Summary,
		Confidence:  analysis.Confidence,
		Status:      model.StatusActive,
		PublishedAt: published,
		CreatedAt:   now,
	}
	if analysis.NeedsReview {
		item.Status = model.StatusPending
	}
	err = s.st.Update(func(st *model.State) error {
		if _, exists := st.Contents[item.ID]; exists {
			return errConflict("content " + item.ID + " already exists")
		}
		st.Contents[item.ID] = item
		return nil
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"content":      item,
		"analysis":     analysis,
		"needs_review": analysis.NeedsReview,
		"review_queue": item.Status == model.StatusPending,
	})
}

func (s *Server) handleContentList(w http.ResponseWriter, r *http.Request, p auth.Principal) {
	statusFilter := strings.TrimSpace(r.URL.Query().Get("status"))
	langFilter := strings.TrimSpace(r.URL.Query().Get("lang"))
	limit := 0
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			limit = n
		}
	}
	if limit == 0 || limit > 200 {
		limit = 200
	}
	offset := 0
	if v := r.URL.Query().Get("offset"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			offset = n
		}
	}
	items := make([]model.Content, 0)
	_ = s.st.Read(func(st *model.State) error {
		for _, c := range st.Contents {
			if c.TenantID != p.TenantID {
				continue
			}
			if statusFilter != "" && c.Status != statusFilter {
				continue
			}
			if langFilter != "" && c.Lang != langFilter {
				continue
			}
			items = append(items, c)
		}
		return nil
	})
	sort.Slice(items, func(i, j int) bool {
		if !items[i].PublishedAt.Equal(items[j].PublishedAt) {
			return items[i].PublishedAt.After(items[j].PublishedAt)
		}
		return items[i].ID < items[j].ID
	})
	if offset > len(items) {
		offset = len(items)
	}
	end := offset + limit
	if end > len(items) {
		end = len(items)
	}
	page := items[offset:end]
	writeJSON(w, http.StatusOK, map[string]any{"items": page, "count": len(page), "total": len(items), "limit": limit, "offset": offset})
}

type reviewRequest struct {
	Decision string   `json:"decision"`
	Lang     string   `json:"lang"`
	Topics   []string `json:"topics"`
}

func (s *Server) handleContentReview(w http.ResponseWriter, r *http.Request, p auth.Principal) {
	id := r.PathValue("id")
	var req reviewRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeErr(w, err)
		return
	}
	decision := strings.ToLower(strings.TrimSpace(req.Decision))
	if decision != "approve" && decision != "reject" {
		writeErr(w, errBadRequest("decision must be approve or reject"))
		return
	}
	if req.Lang != "" && !model.ValidLang(req.Lang) {
		writeErr(w, errBadRequest("lang must be kk, ru or en"))
		return
	}
	var updated model.Content
	err := s.st.Update(func(st *model.State) error {
		c, ok := st.Contents[id]
		if !ok || c.TenantID != p.TenantID {
			return errNotFound("content " + id + " not found")
		}
		if decision == "approve" {
			c.Status = model.StatusActive
		} else {
			c.Status = model.StatusRejected
		}
		if req.Lang != "" {
			c.Lang = req.Lang
		}
		if len(req.Topics) > 0 {
			c.Topics = req.Topics
		}
		c.ReviewedBy = p.Role
		st.Contents[id] = c
		updated = c
		return nil
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"content": updated})
}
