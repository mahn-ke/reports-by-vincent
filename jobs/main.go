package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"
	_ "time/tzdata" // TZ (e.g. Europe/Berlin) decides which day a weigh-in belongs to

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mahn-ke/reports-by-vincent/jobs/notify"
	"github.com/mahn-ke/reports-by-vincent/jobs/workers"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivermigrate"
	"riverqueue.com/riverui"
)

func main() {
	ctx := context.Background()

	pool, err := pgxpool.New(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		slog.Error("failed to connect to database", "err", err)
		os.Exit(1)
	}
	defer pool.Close()

	// Run River schema migrations.
	migrator, err := rivermigrate.New(riverpgxv5.New(pool), nil)
	if err != nil {
		slog.Error("river migrator create", "err", err)
		os.Exit(1)
	}
	if _, err := migrator.Migrate(ctx, rivermigrate.DirectionUp, nil); err != nil {
		slog.Error("river migrate", "err", err)
		os.Exit(1)
	}

	apiURL := os.Getenv("API_INTERNAL_URL")
	if apiURL == "" {
		apiURL = "http://api:8080"
	}
	garminURL := os.Getenv("GARMIN_URL")
	if garminURL == "" {
		garminURL = "http://garmin:8080"
	}

	// Warn at startup if fetcher credentials are absent.
	if os.Getenv("MFP_COOKIE") == "" {
		slog.Warn("MFP_COOKIE not set — MyFitnessPal job will be a no-op")
	}
	if os.Getenv("FITX_EMAIL") == "" || os.Getenv("FITX_PASSWORD") == "" {
		slog.Warn("FITX_EMAIL/FITX_PASSWORD not set — FitX job will be a no-op")
	}
	if os.Getenv("WGER_OAUTH_CLIENT_ID") == "" || os.Getenv("WGER_OAUTH_CLIENT_SECRET") == "" {
		slog.Warn("WGER_OAUTH_CLIENT_ID/SECRET not set — wger token refresh will fail")
	}
	wgerURL := os.Getenv("WGER_URL")
	if wgerURL == "" {
		wgerURL = "https://fitness.by.vincent.mahn.ke"
	}

	appBaseURL := envOr("APP_BASE_URL", "https://reports.by.vincent.mahn.ke")
	notifier := &notify.Gotify{URL: envOr("GOTIFY_URL", "https://notifications.by.vincent.mahn.ke"), Token: os.Getenv("GOTIFY_TOKEN")}
	if !notifier.Enabled() {
		slog.Warn("GOTIFY_TOKEN not set — notifications are disabled")
	}
	health := &workers.SourceHealth{APIBaseURL: apiURL, AppBaseURL: appBaseURL, Notifier: notifier}

	// Assigned after the client is created; only used once jobs run.
	var riverClient *river.Client[pgx.Tx]

	workerPool := river.NewWorkers()
	river.AddWorker(workerPool, &workers.MyFitnessPalWorker{
		MFPCookie:  os.Getenv("MFP_COOKIE"),
		APIBaseURL: apiURL,
		Health:     health,
	})
	river.AddWorker(workerPool, &workers.FitXWorker{
		Email:      os.Getenv("FITX_EMAIL"),
		Password:   os.Getenv("FITX_PASSWORD"),
		APIBaseURL: apiURL,
		Health:     health,
	})
	river.AddWorker(workerPool, &workers.GarminWorker{
		GarminURL:  garminURL,
		APIBaseURL: apiURL,
		Health:     health,
		OnWeighIn: func(ctx context.Context, at time.Time) error {
			_, err := riverClient.Insert(ctx, workers.NewWeighInArgs(at, time.Local), nil)
			return err
		},
	})
	river.AddWorker(workerPool, &workers.WgerWorker{
		WgerURL:      wgerURL,
		ClientID:     os.Getenv("WGER_OAUTH_CLIENT_ID"),
		ClientSecret: os.Getenv("WGER_OAUTH_CLIENT_SECRET"),
		APIBaseURL:   apiURL,
		Health:       health,
	})
	river.AddWorker(workerPool, &workers.WeighInWorker{APIBaseURL: apiURL, AppBaseURL: appBaseURL, Notifier: notifier})
	river.AddWorker(workerPool, &workers.SourceHealthWorker{Health: health})

	// Garmin is polled often over a short window so a weigh-in triggers its check-in quickly;
	// the stored login token means this does not log in each time. The daily run backfills.
	garminPoll := time.Hour
	if v, err := time.ParseDuration(os.Getenv("GARMIN_INTERVAL")); err == nil && v >= 10*time.Minute {
		garminPoll = v
	}

	periodicJobs := []*river.PeriodicJob{
		river.NewPeriodicJob(
			river.PeriodicInterval(24*time.Hour),
			func() (river.JobArgs, *river.InsertOpts) { return workers.MyFitnessPalArgs{}, nil },
			&river.PeriodicJobOpts{RunOnStart: true},
		),
		river.NewPeriodicJob(
			river.PeriodicInterval(24*time.Hour),
			func() (river.JobArgs, *river.InsertOpts) { return workers.FitXArgs{}, nil },
			&river.PeriodicJobOpts{RunOnStart: true},
		),
		river.NewPeriodicJob(
			river.PeriodicInterval(24*time.Hour),
			func() (river.JobArgs, *river.InsertOpts) { return workers.GarminArgs{}, nil },
			&river.PeriodicJobOpts{RunOnStart: true},
		),
		river.NewPeriodicJob(
			river.PeriodicInterval(garminPoll),
			func() (river.JobArgs, *river.InsertOpts) { return workers.GarminArgs{Days: 14}, nil },
			nil,
		),
		river.NewPeriodicJob(
			river.PeriodicInterval(time.Hour),
			func() (river.JobArgs, *river.InsertOpts) { return workers.SourceHealthArgs{}, nil },
			nil,
		),
		river.NewPeriodicJob(
			river.PeriodicInterval(24*time.Hour),
			func() (river.JobArgs, *river.InsertOpts) { return workers.WgerArgs{}, nil },
			&river.PeriodicJobOpts{RunOnStart: true},
		),
	}

	riverClient, err = river.NewClient(riverpgxv5.New(pool), &river.Config{
		Queues: map[string]river.QueueConfig{
			river.QueueDefault: {MaxWorkers: 5},
		},
		Workers:      workerPool,
		PeriodicJobs: periodicJobs,
	})
	if err != nil {
		slog.Error("river client create", "err", err)
		os.Exit(1)
	}

	if err := riverClient.Start(ctx); err != nil {
		slog.Error("river start", "err", err)
		os.Exit(1)
	}

	uiSrv, err := riverui.NewHandler(&riverui.HandlerOpts{
		Endpoints: riverui.NewEndpoints(riverClient, nil),
		Logger:    slog.Default(),
		Prefix:    "/",
	})
	if err != nil {
		slog.Error("riverui handler create", "err", err)
		os.Exit(1)
	}

	// One listener for the River UI and the internal trigger used by the app right after
	// "Connect wger". Port 8080 is only reachable inside the Docker network and on 127.0.0.1.
	mux := http.NewServeMux()
	mux.HandleFunc("POST /trigger/wger", func(w http.ResponseWriter, r *http.Request) {
		if _, err := riverClient.Insert(r.Context(), workers.WgerArgs{}, nil); err != nil {
			slog.Error("enqueue wger job", "err", err)
			http.Error(w, "enqueue failed", http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusAccepted)
	})
	mux.HandleFunc("POST /trigger/myfitnesspal", func(w http.ResponseWriter, r *http.Request) {
		if _, err := riverClient.Insert(r.Context(), workers.MyFitnessPalArgs{}, nil); err != nil {
			slog.Error("enqueue myfitnesspal job", "err", err)
			http.Error(w, "enqueue failed", http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusAccepted)
	})
	mux.HandleFunc("POST /trigger/garmin", func(w http.ResponseWriter, r *http.Request) {
		if _, err := riverClient.Insert(r.Context(), workers.GarminArgs{Days: 30}, nil); err != nil {
			http.Error(w, "enqueue failed", http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusAccepted)
	})
	// The phone snippet for /fix/myfitnesspal (built from the worker's report list).
	mux.HandleFunc("GET /snippet/myfitnesspal", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		io.WriteString(w, workers.MFPSnippet(appBaseURL+"/fix/myfitnesspal/import", r.URL.Query().Get("test") == "1"))
	})
	mux.HandleFunc("POST /import/myfitnesspal", func(w http.ResponseWriter, r *http.Request) {
		var payload workers.MFPImport
		if err := json.NewDecoder(io.LimitReader(r.Body, 2<<20)).Decode(&payload); err != nil {
			http.Error(w, "invalid payload", http.StatusBadRequest)
			return
		}
		days, err := workers.ImportMFP(r.Context(), apiURL, payload, time.Now())
		if err != nil {
			slog.Warn("MFP snippet import failed", "err", err)
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		slog.Info("MFP snippet import", "days", days)
		workers.ReportMFPStatus(r.Context(), apiURL, "done", "Imported from phone", days)
		health.OK(r.Context(), "myfitnesspal")
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"days":`+strconv.Itoa(days)+`}`)
	})
	// Garmin login proxy for /fix/garmin: passes the form to the sidecar and syncs on success.
	mux.HandleFunc("POST /garmin/login", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(io.LimitReader(r.Body, 8<<10))
		req, _ := http.NewRequestWithContext(r.Context(), "POST", garminURL+"/login", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			http.Error(w, `{"error":"Garmin container unreachable"}`, http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		out, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		if resp.StatusCode == http.StatusOK {
			if _, err := riverClient.Insert(r.Context(), workers.GarminArgs{Days: 30}, nil); err != nil {
				slog.Warn("enqueue garmin after login", "err", err)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(resp.StatusCode)
		w.Write(out)
	})
	mux.Handle("/", uiSrv)

	go func() {
		slog.Info("River UI listening on :8080")
		if err := http.ListenAndServe(":8080", mux); err != nil {
			slog.Error("River UI server error", "err", err)
		}
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	slog.Info("Shutting down River worker...")
	if err := riverClient.Stop(ctx); err != nil {
		slog.Error("river stop", "err", err)
	}
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
