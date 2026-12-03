package main

import (
	"net/http"
	"time"
)

func (a *App) handleFocus(w http.ResponseWriter, r *http.Request) {
	var body []BodyMeasurement
	var entries []WorkoutLogEntry
	var exercises []WorkoutExercise
	a.apiGet(r.Context(), "/internal/body", &body)
	a.apiGet(r.Context(), "/internal/workout/entries", &entries)
	a.apiGet(r.Context(), "/internal/workout/exercises", &exercises)
	renderTemplate(w, "focus", computeFocus(time.Now(), profileSex(), body, entries, exercises))
}
