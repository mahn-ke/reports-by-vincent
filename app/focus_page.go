package main

import (
	"net/http"
	"time"
)

func (a *App) handleFocus(w http.ResponseWriter, r *http.Request) {
	var body []BodyMeasurement
	var exercises []WorkoutExercise
	a.apiGet(r.Context(), "/internal/body", &body)
	entries := a.workoutEntries(r.Context(), body)
	a.apiGet(r.Context(), "/internal/workout/exercises", &exercises)
	renderTemplate(w, "focus", computeFocus(time.Now(), profileSex(), body, entries, exercises, profileAssisted()))
}
