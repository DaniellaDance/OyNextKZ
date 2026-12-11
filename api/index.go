// Package handler is the Vercel entrypoint for OyNext.
package handler

import (
	"net/http"
	"strings"
	"sync"

	"github.com/DaniellaDance/OyNextKZ/internal/api"
	"github.com/DaniellaDance/OyNextKZ/internal/inference"
	"github.com/DaniellaDance/OyNextKZ/internal/seed"
	"github.com/DaniellaDance/OyNextKZ/internal/store"
)

var (
	once  sync.Once
	inner http.Handler
)

func initHandler() {
	st, err := store.Open("")
	if err != nil {
		inner = fail("open store: " + err.Error())
		return
	}
	if _, err := seed.Ensure(st); err != nil {
		inner = fail("seed store: " + err.Error())
		return
	}
	srv := api.New(st, api.Config{Scorer: inference.Heuristic(), ModelWeight: 0.4})
	inner = srv.Handler()
}

func fail(msg string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "OyNext init error: "+msg, http.StatusInternalServerError)
	})
}

// Handler serves every request for the Vercel deployment.
func Handler(w http.ResponseWriter, r *http.Request) {
	once.Do(initHandler)
	// The platform rewrite sends traffic to /api/index; the app expects "/".
	if strings.HasPrefix(r.URL.Path, "/api/index") {
		r2 := r.Clone(r.Context())
		r2.URL.Path = "/"
		inner.ServeHTTP(w, r2)
		return
	}
	inner.ServeHTTP(w, r)
}
