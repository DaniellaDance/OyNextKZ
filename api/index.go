// Package handler is the Vercel entrypoint for OyNext.
package handler

import (
	"net/http"
	"strings"
	"sync"

	"github.com/DaniellaDance/OyNextKZ/app"
)

var (
	once  sync.Once
	inner http.Handler
)

// Handler serves every request for the Vercel deployment.
func Handler(w http.ResponseWriter, r *http.Request) {
	once.Do(func() {
		h, err := app.New()
		if err != nil {
			inner = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				http.Error(w, "OyNext init error: "+err.Error(), http.StatusInternalServerError)
			})
			return
		}
		inner = h
	})
	// The platform rewrite sends traffic to /api/index; the app expects "/".
	if strings.HasPrefix(r.URL.Path, "/api/index") {
		r2 := r.Clone(r.Context())
		r2.URL.Path = "/"
		inner.ServeHTTP(w, r2)
		return
	}
	inner.ServeHTTP(w, r)
}
