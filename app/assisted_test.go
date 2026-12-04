package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func weighIn(date string, kg float64) BodyMeasurement {
	t, _ := time.Parse("2006-01-02T15:04", date)
	return BodyMeasurement{MeasuredAt: t, Weight: kg}
}

func TestApplyAssistedUsesTheBodyweightOfThatDay(t *testing.T) {
	body := []BodyMeasurement{weighIn("2026-11-10T07:00", 92), weighIn("2026-11-01T07:00", 90), weighIn("2026-11-20T07:00", 0)}
	entries := []WorkoutLogEntry{
		{Date: "2026-10-20", ExerciseID: 194, Weight: 20, Repetitions: 5}, // before the first weigh-in: the earliest one
		{Date: "2026-11-05", ExerciseID: 194, Weight: 20, Repetitions: 5}, // the latest before: 90
		{Date: "2026-11-10", ExerciseID: 194, Weight: 20, Repetitions: 5}, // weighed that morning: 92
		{Date: "2026-11-25", ExerciseID: 194, Weight: 95, Repetitions: 5}, // more assistance than bodyweight
		{Date: "2026-11-25", ExerciseID: 73, Weight: 60, Repetitions: 5},  // not assisted
	}
	got := applyLoads(entries, body, map[int]bool{194: true})
	for i, want := range []float64{70, 70, 72, 0, 60} {
		if got[i].Weight != want {
			t.Errorf("set %d (%s): want %v kg, got %v", i, got[i].Date, want, got[i].Weight)
		}
	}
	if entries[0].Weight != 20 {
		t.Errorf("the input must not change, got %v", entries[0].Weight)
	}
	if got := applyLoads(entries[:1], nil, map[int]bool{194: true}); got[0].Weight != 0 {
		t.Errorf("without weigh-ins the load is unknown and counts by reps (0), got %v", got[0].Weight)
	}
}

func TestAssistedSetting(t *testing.T) {
	setStoredProfile(t, nil)
	if a := profileAssisted(); len(a) != 2 || !a[194] || !a[475] {
		t.Errorf("default: dips and pull-ups, got %v", a)
	}
	setStoredProfile(t, map[string]string{"assisted": "475,194"})
	if a := profileAssisted(); len(a) != 2 || !a[194] || !a[475] {
		t.Errorf("stored dips and pull-ups, got %v", a)
	}
	setStoredProfile(t, map[string]string{"assisted": assistedNone})
	if a := profileAssisted(); len(a) != 0 {
		t.Errorf("none stored: want none, got %v", a)
	}
	if formatAssisted([]int{475, 194}) != "194,475" || formatAssisted(nil) != assistedNone {
		t.Errorf("format: got %q and %q", formatAssisted([]int{475, 194}), formatAssisted(nil))
	}
}

// Every page loads sets through workoutEntries, so this pins that the loader converts them
func TestWorkoutEntriesConvertsAssistedSets(t *testing.T) {
	setStoredProfile(t, map[string]string{"assisted": "194"})
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/internal/workout/entries":
			w.Write([]byte(`[{"exercise_id":194,"date":"2026-11-05","weight":20,"repetitions":5}]`))
		case "/internal/body":
			w.Write([]byte(`[{"measured_at":"2026-11-01T07:00:00Z","weight":90}]`))
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
	defer api.Close()
	got := (&App{apiURL: api.URL}).workoutEntries(t.Context(), nil)
	if len(got) != 1 || got[0].Weight != 70 {
		t.Errorf("20 kg assistance at 90 kg: want 70 kg, got %+v", got)
	}
}

func TestApplyLoadsAddsBodyweightToBodyweightSets(t *testing.T) {
	body := []BodyMeasurement{weighIn("2026-11-01T07:00", 88), weighIn("2026-12-01T07:00", 92)}
	entries := []WorkoutLogEntry{
		{Date: "2026-11-15", ExerciseID: 458, Weight: 0, Repetitions: 60, Timed: true, Bodyweight: true},
		{Date: "2026-12-02", ExerciseID: 458, Weight: 5, Repetitions: 60, Timed: true, Bodyweight: true},
	}
	got := applyLoads(entries, body, nil)
	if got[0].Weight != 88 || got[1].Weight != 97 {
		t.Errorf("plank: want 88 kg (bodyweight that day) and 97 kg (92 + 5 added), got %v and %v", got[0].Weight, got[1].Weight)
	}
	if got := applyLoads(entries[1:], nil, nil); got[0].Weight != 5 {
		t.Errorf("without weigh-ins the added weight stays, got %v", got[0].Weight)
	}
}
