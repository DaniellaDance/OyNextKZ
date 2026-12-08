// Command oynext runs the OyNext personalisation and analytics platform.
//
// Usage:
//
//	go run ./cmd/oynext -addr :8080 -data data/oynext.json -seed=true
//
// The demo seed prints API keys for the demo tenant on startup.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"log/slog"
	"os/signal"
	"syscall"
	"time"

	"github.com/DaniellaDance/OyNextKZ/internal/api"
	"github.com/DaniellaDance/OyNextKZ/internal/inference"
	"github.com/DaniellaDance/OyNextKZ/internal/seed"
	"github.com/DaniellaDance/OyNextKZ/internal/speech"
	"github.com/DaniellaDance/OyNextKZ/internal/store"
)

func main() {
	addr := flag.String("addr", ":8080", "HTTP listen address")
	dataPath := flag.String("data", "data/oynext.json", "path to the JSON state file (empty = in-memory)")
	doSeed := flag.Bool("seed", true, "seed demo tenant/content when the store is empty")
	flag.Parse()

	st, err := store.Open(*dataPath)
	if err != nil {
		log.Fatalf("open store: %v", err)
	}
	if *doSeed {
		created, err := seed.Ensure(st)
		if err != nil {
			log.Fatalf("seed store: %v", err)
		}
		if created {
			log.Printf("seeded demo tenant %q", seed.TenantID)
		}
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	scorer, err := inference.Load(ctx, inference.FromEnv())
	if err != nil {
		log.Printf("model: %v; falling back to heuristic scorer", err)
		scorer = inference.Heuristic()
	}
	defer scorer.Close()
	transcriber, err := speech.New(speech.FromEnv())
	if err != nil {
		log.Printf("asr: %v; speech transcription unavailable", err)
		transcriber, _ = speech.New(speech.Config{})
	}
	defer transcriber.Close()

	srv := api.New(st, api.Config{
		Scorer:      scorer,
		ModelWeight: inference.FromEnv().ModelWeight,
		Transcriber: transcriber,
		Logger:      slog.Default(),
	})
	httpServer := &http.Server{
		Addr:              *addr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	log.Printf("OyNext listening on %s (data=%q)", *addr, *dataPath)
	log.Printf("demo keys: ingest=%s editor=%s analyst=%s reader=%s admin=%s",
		seed.IngestToken, seed.EditorToken, seed.AnalystToken, seed.ReaderToken, seed.AdminToken)

	errCh := make(chan error, 1)
	go func() {
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	select {
	case err := <-errCh:
		log.Fatalf("server error: %v", err)
	case <-ctx.Done():
		log.Print("shutting down")
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		fmt.Fprintf(os.Stderr, "shutdown: %v\n", err)
		os.Exit(1)
	}
	log.Print("stopped")
}
