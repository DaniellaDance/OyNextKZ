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
	"github.com/DaniellaDance/OyNextKZ/internal/recommend"
	"github.com/DaniellaDance/OyNextKZ/internal/speech"
)

// ---------- search and speech ----------

type searchRequest struct {
	Query string `json:"query"`
	Lang  string `json:"lang"`
	Limit int    `json:"limit"`
}

func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request, p auth.Principal) {
	var req searchRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeErr(w, err)
		return
	}
	if strings.TrimSpace(req.Query) == "" {
		writeErr(w, errBadRequest("query is required"))
		return
	}
	if req.Lang != "" && !model.ValidLang(req.Lang) {
		writeErr(w, errBadRequest("lang must be kk, ru or en"))
		return
	}
	var items []recommend.Item
	_ = s.st.Read(func(st *model.State) error {
		items = recommend.Search(st, p.TenantID, req.Query, req.Lang, req.Limit)
		return nil
	})
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "count": len(items), "query": req.Query})
}

type speechResponse struct {
	Transcript string           `json:"transcript"`
	Lang       string           `json:"lang"`
	Model      string           `json:"model"`
	Items      []recommend.Item `json:"items"`
}

func (s *Server) handleSpeechQuery(w http.ResponseWriter, r *http.Request, p auth.Principal) {
	lang := strings.TrimSpace(r.URL.Query().Get("lang"))
	subjectID := strings.TrimSpace(r.URL.Query().Get("subject_id"))
	if lang != "" && !model.ValidLang(lang) {
		writeErr(w, errBadRequest("lang must be kk, ru or en"))
		return
	}
	if lang == "" {
		lang = "kk"
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 25<<20))
	if err != nil {
		writeErr(w, errBadRequest("cannot read audio body"))
		return
	}
	if len(body) == 0 {
		writeErr(w, errBadRequest("empty audio body; send a WAV file as the request body"))
		return
	}
	res, err := s.transcriber.Transcribe(r.Context(), body, lang)
	if err != nil {
		if errors.Is(err, speech.ErrModelUnavailable) {
			writeJSON(w, http.StatusServiceUnavailable, &apiError{
				Status:  http.StatusServiceUnavailable,
				Code:    "asr_unavailable",
				Message: "no acoustic model is configured; set OYNEXT_ASR_MODEL/OYNEXT_ASR_VOCAB or rebuild with -tags onnx",
			})
			return
		}
		writeErr(w, errBadRequest(err.Error()))
		return
	}
	items := make([]recommend.Item, 0)
	_ = s.st.Read(func(st *model.State) error {
		items = recommend.Search(st, p.TenantID, res.Text, firstNonEmpty(res.Lang, lang), 10)
		return nil
	})
	// Touch the subject profile only when consent exists; never block on it.
	if subjectID != "" {
		_ = subjectID
	}
	writeJSON(w, http.StatusOK, speechResponse{
		Transcript: res.Text,
		Lang:       firstNonEmpty(res.Lang, lang),
		Model:      res.Model,
		Items:      items,
	})
}

func (s *Server) handleTrainingExport(w http.ResponseWriter, r *http.Request, p auth.Principal) {
	tenantID, err := resolveTenant(p, r)
	if err != nil {
		writeErr(w, err)
		return
	}
	langFilter := strings.TrimSpace(r.URL.Query().Get("lang"))
	w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	enc := json.NewEncoder(w)
	_ = s.st.Read(func(st *model.State) error {
		for _, c := range st.Contents {
			if c.TenantID != tenantID || c.Status != model.StatusActive {
				continue
			}
			if langFilter != "" && c.Lang != langFilter {
				continue
			}
			_ = enc.Encode(map[string]any{
				"content_id":   c.ID,
				"type":         c.Type,
				"lang":         c.Lang,
				"topics":       c.Topics,
				"tags":         c.Tags,
				"views":        c.Views,
				"reads":        c.Reads,
				"completes":    c.Completes,
				"clicks":       c.Clicks,
				"published_at": c.PublishedAt.UTC().Format(time.RFC3339),
			})
		}
		return nil
	})
}
