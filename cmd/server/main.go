package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"sync"
	"syscall"

	"github.com/incident-triage/incident_triage/internal/classifier"
	"github.com/incident-triage/incident_triage/internal/config"
	"github.com/incident-triage/incident_triage/internal/domain"
	"github.com/incident-triage/incident_triage/internal/recommender"
	"github.com/incident-triage/incident_triage/internal/store"
	"github.com/incident-triage/incident_triage/internal/stream"
)

func main() {
	log.SetFlags(log.LstdFlags | log.Lshortfile)

	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("config: %v", err)
	}

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	// ── Store ────────────────────────────────────────────────────────────────
	st, err := store.NewPostgresStore(cfg.DSN())
	if err != nil {
		log.Fatalf("store: %v", err)
	}
	defer st.Close()
	log.Println("connected to database")

	// ── Classifier ───────────────────────────────────────────────────────────
	clf, err := classifier.NewADKClassifier(ctx, cfg.GoogleAPIKey, cfg.GeminiModel)
	if err != nil {
		log.Fatalf("classifier: %v", err)
	}
	log.Printf("classifier ready (model: %s)", cfg.GeminiModel)

	// ── Recommender ──────────────────────────────────────────────────────────
	rec, err := recommender.NewADKRecommender(ctx, cfg.GoogleAPIKey, cfg.GeminiModel)
	if err != nil {
		log.Fatalf("recommender: %v", err)
	}
	log.Printf("recommender ready (model: %s)", cfg.GeminiModel)

	// ── Stream reader ────────────────────────────────────────────────────────
	var reader stream.Reader
	switch cfg.StreamSource {
	case "csv":
		reader = &stream.CSVReader{Path: cfg.CSVPath}
		log.Printf("stream source: csv (%s)", cfg.CSVPath)
	default:
		reader = &stream.HTTPStreamReader{URL: cfg.IncidentStreamURL, Token: cfg.IncidentStreamToken}
		log.Printf("stream source: http (%s)", cfg.IncidentStreamURL)
	}

	// ── Pipeline ─────────────────────────────────────────────────────────────
	tickets, streamErrs := reader.Read(ctx)

	var wg sync.WaitGroup

	// Worker pool.
	for i := range cfg.WorkerCount {
		wg.Add(1)
		go func(workerID int) {
			defer wg.Done()
			processWorker(ctx, workerID, tickets, clf, rec, st)
		}(i + 1)
	}

	// Log stream errors without stopping the pipeline.
	go func() {
		for err := range streamErrs {
			log.Printf("stream error: %v", err)
		}
	}()

	wg.Wait()
	log.Println("pipeline finished")
}

func processWorker(
	ctx context.Context,
	workerID int,
	tickets <-chan domain.Ticket,
	clf *classifier.ADKClassifier,
	rec *recommender.ADKRecommender,
	st *store.PostgresStore,
) {
	for t := range tickets {
		if ctx.Err() != nil {
			return
		}

		classified, err := clf.Classify(ctx, t)
		if err != nil {
			log.Printf("[worker %d] classify %s: %v", workerID, t.Number, err)
			continue
		}
		if classified.AlertType == "" {
			log.Printf("[worker %d] %s — no match, skipping", workerID, t.Number)
			continue
		}
		log.Printf("[worker %d] %s — %s alert detected", workerID, t.Number, classified.AlertType)

		recommendation, err := rec.Recommend(ctx, classified)
		if err != nil {
			log.Printf("[worker %d] recommend %s: %v", workerID, t.Number, err)
			continue
		}

		if err := st.Save(ctx, recommendation); err != nil {
			log.Printf("[worker %d] save %s: %v", workerID, t.Number, err)
			continue
		}

		log.Printf("[worker %d] %s — recommendation saved", workerID, t.Number)
	}
}
