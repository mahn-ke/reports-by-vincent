package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"sort"
	"time"

	"github.com/go-chi/chi/v5"
)

// syncCheckpoints returns the stored checkpoints after inserting the ones the data yields but the
// database is missing (all of them on first use, so past checkpoints appear retroactively).
func (a *App) syncCheckpoints(ctx context.Context) ([]Checkpoint, error) {
	var stored []Checkpoint
	if _, err := a.apiGetStatus(ctx, "/internal/checkpoints", &stored); err != nil {
		return nil, err
	}
	var body []BodyMeasurement
	var entries []WorkoutLogEntry
	var exercises []WorkoutExercise
	var nutrition []NutritionLog
	a.apiGet(ctx, "/internal/body", &body)
	a.apiGet(ctx, "/internal/workout/entries", &entries)
	a.apiGet(ctx, "/internal/workout/exercises", &exercises)
	a.apiGet(ctx, "/internal/nutrition", &nutrition)

	have := map[string]bool{}
	for _, c := range stored {
		have[c.Week] = true
	}
	var missing []Checkpoint
	for _, c := range computeCheckpoints(time.Now(), body, entries, exercises, nutrition) {
		if !have[c.Week] {
			missing = append(missing, c)
		}
	}
	if len(missing) > 0 {
		if err := a.apiPost(ctx, "/internal/checkpoints", missing, nil); err != nil {
			slog.Warn("storing checkpoints failed", "err", err)
		} else {
			slog.Info("generated checkpoints", "count", len(missing))
		}
		stored = append(stored, missing...)
		sort.Slice(stored, func(i, j int) bool { return stored[i].Week < stored[j].Week })
	}
	return stored, nil
}

type checkpointRow struct {
	Checkpoint
	Cmp CPComparison
}

type checkpointsPageData struct {
	CSRF  string
	Rows  []checkpointRow // newest first
	Error string
}

func (a *App) handleCheckpoints(w http.ResponseWriter, r *http.Request) {
	all, err := a.syncCheckpoints(r.Context())
	data := checkpointsPageData{CSRF: a.csrfToken(w, r)}
	if err != nil {
		slog.Error("loading checkpoints failed", "err", err)
		data.Error = "Checkpoints could not be loaded."
	}
	for i := len(all) - 1; i >= 0; i-- {
		data.Rows = append(data.Rows, checkpointRow{all[i], compareCheckpoints(all[i], defaultRef(all, all[i]))})
	}
	renderTemplate(w, "checkpoints", data)
}

type checkpointDetailData struct {
	Cur        Checkpoint
	Cmp        CPComparison
	Refs       []Checkpoint // earlier checkpoints at about the same weight
	Prev, Next *Checkpoint
	AllEarlier []Checkpoint
}

func (a *App) handleCheckpoint(w http.ResponseWriter, r *http.Request) {
	all, err := a.syncCheckpoints(r.Context())
	if err != nil {
		http.Error(w, "failed to load checkpoints", http.StatusInternalServerError)
		return
	}
	week := chi.URLParam(r, "week")
	if week == "latest" && len(all) > 0 {
		week = all[len(all)-1].Week
	}
	idx := -1
	for i, c := range all {
		if c.Week == week {
			idx = i
		}
	}
	if idx < 0 {
		http.NotFound(w, r)
		return
	}
	cur := all[idx]
	data := checkpointDetailData{Cur: cur, Refs: sameWeightRefs(all, cur)}
	if idx > 0 {
		data.Prev = &all[idx-1]
	}
	if idx+1 < len(all) {
		data.Next = &all[idx+1]
	}
	for i := idx - 1; i >= 0; i-- {
		data.AllEarlier = append(data.AllEarlier, all[i])
	}
	ref := defaultRef(all, cur)
	if vs := r.URL.Query().Get("vs"); vs != "" {
		for i := range all[:idx] {
			if all[i].Week == vs {
				ref = &all[i]
			}
		}
	}
	data.Cmp = compareCheckpoints(cur, ref)
	renderTemplate(w, "checkpoint", data)
}

// handleCheckpointsRegenerate drops all stored checkpoints and rebuilds them from the current data
// (after a backfill or a change of the detection rules).
func (a *App) handleCheckpointsRegenerate(w http.ResponseWriter, r *http.Request) {
	req, _ := http.NewRequestWithContext(r.Context(), http.MethodDelete, a.apiURL+"/internal/checkpoints", nil)
	resp, err := internalClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		if err == nil {
			resp.Body.Close()
			err = fmt.Errorf("status %d", resp.StatusCode)
		}
		slog.Error("deleting checkpoints failed", "err", err)
		http.Error(w, "regenerating failed", http.StatusBadGateway)
		return
	}
	resp.Body.Close()
	http.Redirect(w, r, "/checkpoints", http.StatusFound)
}
