// Package app wires the OyNext server for hosts that only need an
// http.Handler, such as serverless platforms.
package app

import (
	"net/http"

	"github.com/DaniellaDance/OyNextKZ/internal/api"
	"github.com/DaniellaDance/OyNextKZ/internal/inference"
	"github.com/DaniellaDance/OyNextKZ/internal/seed"
	"github.com/DaniellaDance/OyNextKZ/internal/store"
)

// New builds an in-memory, seeded server and returns its handler.
func New() (http.Handler, error) {
	st, err := store.Open("")
	if err != nil {
		return nil, err
	}
	if _, err := seed.Ensure(st); err != nil {
		return nil, err
	}
	srv := api.New(st, api.Config{Scorer: inference.Heuristic(), ModelWeight: 0.4})
	return srv.Handler(), nil
}
