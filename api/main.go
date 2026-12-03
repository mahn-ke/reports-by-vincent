package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"

	"github.com/go-chi/chi/v5"
	chimw "github.com/go-chi/chi/v5/middleware"
	"github.com/mahn-ke/reports-by-vincent/api/db"
	"github.com/mahn-ke/reports-by-vincent/api/handlers"
	apimw "github.com/mahn-ke/reports-by-vincent/api/middleware"
)

func main() {
	ctx := context.Background()

	pool, err := db.NewPool(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		slog.Error("failed to connect to database", "err", err)
		os.Exit(1)
	}
	defer pool.Close()

	if err := db.Migrate(ctx, pool); err != nil {
		slog.Error("failed to run migrations", "err", err)
		os.Exit(1)
	}

	h := handlers.New(pool)
	r := chi.NewRouter()
	r.Use(chimw.Logger)
	r.Use(chimw.Recoverer)

	r.Get("/health", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })

	// Internal routes — accessible only within the Docker network, no auth required.
	r.Route("/internal", func(r chi.Router) {
		r.Get("/nutrition", h.ListNutrition)
		r.Post("/nutrition", h.UpsertNutrition)
		r.Get("/training", h.ListTraining)
		r.Post("/training", h.UpsertTraining)
		r.Get("/body", h.ListBody)
		r.Post("/body", h.UpsertBody)
		r.Get("/workout/exercises", h.ListWorkoutExercises)
		r.Post("/workout/exercises", h.UpsertWorkoutExercises)
		r.Get("/workout/entries", h.ListWorkoutLogEntries)
		r.Post("/workout/entries", h.UpsertWorkoutLogEntries)
		r.Get("/workout/sessions", h.ListWorkoutSessions)
		r.Post("/workout/sessions", h.UpsertWorkoutSessions)
		r.Get("/workout/plan", h.ListWorkoutPlanDays)
		r.Post("/workout/plan", h.ReplaceWorkoutPlanDays)
		// wger OAuth tokens: internal only, never expose under /api.
		r.Get("/wger/oauth", h.GetWgerOAuth)
		r.Post("/wger/oauth", h.PutWgerOAuth)
		r.Get("/wger/sync-status", h.GetWgerSyncStatus)
		r.Post("/wger/sync-status", h.PutWgerSyncStatus)
		// MyFitnessPal session cookie: internal only, never expose under /api.
		r.Get("/mfp/session", h.GetMFPSession)
		r.Post("/mfp/session", h.PutMFPSession)
		r.Get("/mfp/sync-status", h.GetMFPSyncStatus)
		r.Post("/mfp/sync-status", h.PutMFPSyncStatus)
		r.Post("/mfp/session/manual", h.PutMFPManualSession)
		// Source health, check-ins and recommendation engine state.
		r.Get("/source-status", h.ListSourceStatus)
		r.Post("/source-status/{source}", h.PutSourceStatus)
		r.Post("/source-status/{source}/notified", h.MarkSourceNotified)
		r.Post("/checkins", h.CreateCheckin)
		r.Get("/checkins", h.ListCheckins)
		r.Get("/checkins/latest", h.LatestCheckin)
		r.Get("/checkins/{id}", h.GetCheckin)
		r.Post("/checkins/{id}", h.CompleteCheckin)
		r.Post("/recommendation-runs", h.CreateRecommendationRun)
		r.Get("/recommendation-runs/{id}", h.GetRecommendationRun)
		r.Post("/recommendation-runs/{id}/actions", h.DecideRecommendation)
		r.Get("/recommendation-actions/accepted", h.ListAcceptedActions)
		r.Get("/phases", h.ListPhases)
		r.Post("/phases", h.StartPhase)
		r.Get("/checkpoints", h.ListCheckpoints)
		r.Post("/checkpoints", h.CreateCheckpoints)
		r.Delete("/checkpoints", h.DeleteCheckpoints)
		r.Get("/settings", h.ListSettings)
		r.Post("/settings", h.PutSettings)
	})

	// OIDC-protected, admin-only routes for external clients (exposed via nginx at /api/). Skipped if OIDC_ISSUER is not configured.
	issuer := os.Getenv("OIDC_ISSUER")
	clientID := os.Getenv("OIDC_CLIENT_ID")
	if issuer != "" && clientID != "" {
		verifier, err := apimw.NewOIDCVerifier(ctx, issuer)
		if err != nil {
			slog.Error("OIDC provider discovery failed", "err", err)
			os.Exit(1)
		}
		r.Route("/api", func(r chi.Router) {
			r.Use(apimw.OIDCMiddleware(verifier, clientID))
			r.Get("/nutrition", h.ListNutrition)
			r.Get("/training", h.ListTraining)
			r.Get("/body", h.ListBody)
			r.Get("/workout/exercises", h.ListWorkoutExercises)
			r.Get("/workout/entries", h.ListWorkoutLogEntries)
			r.Get("/workout/sessions", h.ListWorkoutSessions)
		})
	} else {
		slog.Warn("OIDC_ISSUER not set — /api/* routes disabled")
	}

	slog.Info("API listening on :8080")
	if err := http.ListenAndServe(":8080", r); err != nil {
		slog.Error("server error", "err", err)
		os.Exit(1)
	}
}
