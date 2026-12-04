package main

import (
	"net/http"
	"sort"
	"time"
)

// focusPageData is the report as of now plus the timeline the page scrubs through.
type focusPageData struct {
	FocusReport
	// Cards are the groups of the report, then every group that appears only at an earlier date (hidden
	// until the timeline reaches it), so the script has an element for every group.
	Cards    []FocusGroup
	Timeline []FocusSnapshot
}

func focusPage(now time.Time, sex string, body []BodyMeasurement, entries []WorkoutLogEntry,
	exercises []WorkoutExercise, assisted map[int]bool) focusPageData {
	d := focusPageData{FocusReport: computeFocus(now, sex, body, entries, exercises, assisted)}
	if d.Problem != "" {
		return d // nothing to scrub through without sex or weigh-ins
	}
	d.Timeline = focusTimeline(now, sex, body, entries, exercises, assisted)
	d.Cards = append(d.Cards, d.Groups...)
	seen := map[string]bool{}
	for _, g := range d.Groups {
		seen[g.Name] = true
	}
	var past []string
	for _, s := range d.Timeline {
		for _, g := range s.Groups {
			if !seen[g.Name] {
				seen[g.Name] = true
				past = append(past, g.Name)
			}
		}
	}
	sort.Strings(past)
	for _, name := range past {
		d.Cards = append(d.Cards, FocusGroup{Name: name, Status: "absent"})
	}
	return d
}

func (a *App) handleFocus(w http.ResponseWriter, r *http.Request) {
	var body []BodyMeasurement
	var exercises []WorkoutExercise
	a.apiGet(r.Context(), "/internal/body", &body)
	entries := a.workoutEntries(r.Context(), body)
	a.apiGet(r.Context(), "/internal/workout/exercises", &exercises)
	renderTemplate(w, "focus", focusPage(time.Now(), profileSex(), body, entries, exercises, profileAssisted()))
}
