package main

import (
	"testing"
	"time"
)

func progressFixture(weeks int, weightStep, loadStep float64) ([]BodyMeasurement, []WorkoutLogEntry, []WorkoutExercise) {
	exercises := []WorkoutExercise{
		{ID: 1, Name: "Bench", Category: "Chest", Muscles: []string{"Chest"}},
		{ID: 2, Name: "Squat", Category: "Legs", Muscles: []string{"Quads"}},
		{ID: 3, Name: "Row machine", Category: "Cardio"},
	}
	start := time.Date(2026, 9, 7, 0, 0, 0, 0, time.UTC) // a Monday
	var body []BodyMeasurement
	var entries []WorkoutLogEntry
	for w := 0; w < weeks; w++ {
		d := start.AddDate(0, 0, 7*w+2) // Wednesday
		body = append(body, BodyMeasurement{MeasuredAt: d, Weight: 90 + weightStep*float64(w)})
		ds := d.Format("2006-01-02")
		for _, id := range []int{1, 2} {
			for s := 0; s < 3; s++ {
				entries = append(entries, WorkoutLogEntry{ExerciseID: id, Date: ds, Weight: 80 + loadStep*float64(w), Repetitions: 8})
			}
		}
		entries = append(entries, WorkoutLogEntry{ExerciseID: 3, Date: ds, Weight: 0, Repetitions: 20})
	}
	return body, entries, exercises
}

func TestBuildProgressWeeks(t *testing.T) {
	body, entries, exercises := progressFixture(4, -0.5, 2.5)
	// A gap week: weigh-in only, two weeks after the last training week.
	body = append(body, BodyMeasurement{MeasuredAt: time.Date(2026, 10, 14, 7, 0, 0, 0, time.UTC), Weight: 88})
	weeks := buildProgress(body, entries, exercises)
	if len(weeks) != 6 {
		t.Fatalf("got %d weeks, want 6 (incl. one empty week)", len(weeks))
	}
	if weeks[0].Week != "2026-09-07" || weeks[0].Sets != 6 {
		t.Errorf("week 0 = %+v, want Monday 2026-09-07 with 6 sets (cardio excluded)", weeks[0])
	}
	if weeks[0].VolumeLoad != 6*80*8 {
		t.Errorf("volume load = %v", weeks[0].VolumeLoad)
	}
	if weeks[4].WeightKg != nil || weeks[4].Sets != 0 || weeks[4].Strength != nil {
		t.Errorf("empty week should be empty: %+v", weeks[4])
	}
	if weeks[5].Strength != nil || weeks[5].WeightKg == nil {
		t.Errorf("weigh-in-only week: %+v", weeks[5])
	}
	if !(*weeks[3].Strength > *weeks[0].Strength) {
		t.Errorf("strength should rise: %v -> %v", *weeks[0].Strength, *weeks[3].Strength)
	}
	if weeks[3].RelStr == nil || !(*weeks[3].RelStr > *weeks[3].Strength) {
		t.Errorf("relative strength should exceed strength when weight dropped: %+v", weeks[3])
	}
}

func TestProgressVerdict(t *testing.T) {
	cases := []struct {
		name               string
		weightStep, loadSt float64
		tone, headline     string
	}{
		{"cut, stronger", -0.4, 2, "success", "Losing weight, getting stronger"},
		{"cut, weaker", -0.4, -2, "danger", "Losing weight and strength"},
		{"bulk, stronger", 0.3, 2, "info", "Gaining weight, getting stronger"},
		{"bulk, flat", 0.3, 0, "warning", "Gaining weight without getting stronger"},
		{"flat", 0, 0, "secondary", "Weight and strength both stable"},
	}
	for _, c := range cases {
		body, entries, exercises := progressFixture(10, c.weightStep, c.loadSt)
		v := progressVerdict(buildProgress(body, entries, exercises))
		if !v.Valid || v.Tone != c.tone || v.Headline != c.headline {
			t.Errorf("%s: got %+v", c.name, v)
		}
		if v.Weeks != progressTrendWeeks {
			t.Errorf("%s: verdict should read the last %d weeks, got %d", c.name, progressTrendWeeks, v.Weeks)
		}
	}
	if v := progressVerdict(nil); v.Valid {
		t.Errorf("no data should be invalid: %+v", v)
	}
}

func TestHoldsCountAsSetsButNotAsLoadOrStrength(t *testing.T) {
	ex := []WorkoutExercise{{ID: 1, Name: "Bench", Muscles: []string{"Chest"}}, {ID: 458, Name: "Plank", Muscles: []string{"Abs"}}}
	entries := []WorkoutLogEntry{
		{ExerciseID: 1, Date: "2026-11-02", Weight: 80, Repetitions: 8},
		{ExerciseID: 458, Date: "2026-11-02", Weight: 90, Repetitions: 5, Timed: true}, // 5 s at 90 kg: no e1RM
	}
	weeks := buildProgress(nil, entries, ex)
	if weeks[0].Sets != 2 || weeks[0].VolumeLoad != 80*8 {
		t.Errorf("want 2 sets and the bench's 640 kg only, got %+v", weeks[0])
	}
}
