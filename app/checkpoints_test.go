package main

import (
	"html/template"
	"io"
	"strings"
	"testing"
	"time"
)

// cpFixture: 30 weeks; weight drops 90 → 86 kg over 15 weeks, then climbs back; loads rise steadily.
func cpFixture() ([]BodyMeasurement, []WorkoutLogEntry, []WorkoutExercise, []NutritionLog) {
	exercises := []WorkoutExercise{
		{ID: 1, Name: "Bench", Category: "Chest", Muscles: []string{"Chest"}},
		{ID: 2, Name: "Squat", Category: "Legs", Muscles: []string{"Quads"}},
		{ID: 3, Name: "Row machine", Category: "Cardio"},
	}
	start := time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC) // a Monday
	var body []BodyMeasurement
	var entries []WorkoutLogEntry
	var nutrition []NutritionLog
	for w := 0; w < 30; w++ {
		wt := 90 - 4*float64(w)/15
		if w > 15 {
			wt = 86 + 4*float64(w-15)/15
		}
		for d := 0; d < 7; d++ {
			day := start.AddDate(0, 0, 7*w+d)
			nutrition = append(nutrition, NutritionLog{Date: day.Format("2006-01-02"), Calories: 2400, Protein: 170})
		}
		d := start.AddDate(0, 0, 7*w+2)
		body = append(body, BodyMeasurement{MeasuredAt: d, Weight: wt, BodyFat: 20 - float64(w)*0.1})
		for _, id := range []int{1, 2} {
			for s := 0; s < 3; s++ {
				entries = append(entries, WorkoutLogEntry{ExerciseID: id, Date: d.Format("2006-01-02"), Weight: 80 + float64(w), Repetitions: 8})
			}
		}
		entries = append(entries, WorkoutLogEntry{ExerciseID: 3, Date: d.Format("2006-01-02"), Repetitions: 20})
	}
	return body, entries, exercises, nutrition
}

func TestComputeCheckpoints(t *testing.T) {
	body, entries, exercises, nutrition := cpFixture()
	now := time.Date(2026, 7, 29, 12, 0, 0, 0, time.UTC) // week 29 is running
	cps := computeCheckpoints(now, body, entries, exercises, nutrition)
	if len(cps) < 4 {
		t.Fatalf("got %d checkpoints, want several: %+v", len(cps), cps)
	}
	if cps[0].Reason != "first" || cps[0].Week != "2026-01-26" {
		t.Errorf("first = %s %s, want first at week 4 (2026-01-26)", cps[0].Reason, cps[0].Week)
	}
	reasons := map[string]bool{}
	for i, c := range cps {
		reasons[c.Reason] = true
		if c.Week >= mondayKey(now) {
			t.Errorf("checkpoint in the running week: %s", c.Week)
		}
		if i > 0 {
			a, _ := time.Parse("2006-01-02", cps[i-1].Week)
			b, _ := time.Parse("2006-01-02", c.Week)
			if b.Sub(a) < cpMinGapWeeks*7*24*time.Hour {
				t.Errorf("checkpoints %s and %s too close", cps[i-1].Week, c.Week)
			}
		}
	}
	if !reasons["revisit"] {
		t.Errorf("climbing back through earlier weights should give a revisit: %v", reasons)
	}
	s := cps[0].Snapshot
	if s.Sets != 6 || s.Sessions != 1 || len(s.Lifts) != 2 || s.MuscleSets["Chest"] != 3 {
		t.Errorf("snapshot = %+v, want 6 sets/week (cardio excluded), 1 session, 2 lifts, 3 chest sets", s)
	}
	if s.Kcal == nil || *s.Kcal != 2400 || s.ProteinG == nil || *s.ProteinG != 170 || s.NutritionDays != 28 {
		t.Errorf("nutrition = %v %v %d", s.Kcal, s.ProteinG, s.NutritionDays)
	}

	// The last revisit compares with an earlier checkpoint at the same weight and sees progress.
	var rev Checkpoint
	for _, c := range cps {
		if c.Reason == "revisit" {
			rev = c
		}
	}
	ref := defaultRef(cps, rev)
	if ref == nil || absf(ref.Snapshot.WeightKg-rev.Snapshot.WeightKg) > cpSimilarKg {
		t.Fatalf("revisit %s should have a same-weight reference, got %+v", rev.Week, ref)
	}
	cmp := compareCheckpoints(rev, ref)
	if !cmp.SameWeight || cmp.Tone != "success" || !strings.HasPrefix(cmp.Headline, "Progressing") {
		t.Errorf("cmp = %q (%s), want progressing at the same weight", cmp.Headline, cmp.Tone)
	}
	if len(cmp.Keep) == 0 || len(cmp.Gainers) != 2 {
		t.Errorf("keep = %v, gainers = %v", cmp.Keep, cmp.Gainers)
	}
}

func absf(f float64) float64 {
	if f < 0 {
		return -f
	}
	return f
}

func TestCompareCheckpointsRegression(t *testing.T) {
	p := func(f float64) *float64 { return &f }
	ref := Checkpoint{Week: "2026-03-02", Snapshot: CheckpointSnapshot{WeightKg: 82, Sets: 60, Sessions: 4, Volume: 40000,
		ProteinG: p(160), Lifts: []CheckpointLift{{1, "Bench", 100}, {2, "Squat", 140}, {3, "Row", 90}},
		MuscleSets: map[string]float64{"Chest": 12, "Back": 14}}}
	cur := Checkpoint{Week: "2026-09-07", Snapshot: CheckpointSnapshot{WeightKg: 82.4, Sets: 40, Sessions: 3, Volume: 30000,
		ProteinG: p(115), Lifts: []CheckpointLift{{1, "Bench", 95}, {2, "Squat", 130}, {3, "Row", 90}},
		MuscleSets: map[string]float64{"Chest": 10}}}
	c := compareCheckpoints(cur, &ref)
	if c.Tone != "danger" || !strings.HasPrefix(c.Headline, "Regressing") {
		t.Errorf("headline = %q (%s)", c.Headline, c.Tone)
	}
	if len(c.Watch) < 4 || len(c.Keep) != 0 {
		t.Errorf("watch = %v, keep = %v", c.Watch, c.Keep)
	}
	if len(c.Losers) != 2 || c.Losers[0].Name != "Squat" && c.Losers[0].Name != "Bench" {
		t.Errorf("losers = %+v", c.Losers)
	}
	if len(c.Muscles) != 2 {
		t.Errorf("muscles should include the dropped group: %+v", c.Muscles)
	}
	if none := compareCheckpoints(cur, nil); none.Headline == "" || len(none.Indicators) != 0 {
		t.Errorf("no ref: %+v", none)
	}
}

func TestCheckpointTemplatesRender(t *testing.T) {
	body, entries, exercises, nutrition := cpFixture()
	cps := computeCheckpoints(time.Date(2026, 7, 29, 0, 0, 0, 0, time.UTC), body, entries, exercises, nutrition)
	last := cps[len(cps)-1]
	row := checkpointRow{last, compareCheckpoints(last, defaultRef(cps, last))}
	cases := map[string]any{
		"checkpoints": checkpointsPageData{Rows: []checkpointRow{row}},
		"checkpoint": checkpointDetailData{Cur: last, Cmp: row.Cmp, Refs: sameWeightRefs(cps, last),
			Prev: &cps[0], AllEarlier: cps[:len(cps)-1]},
		"dashboard": dashboardData{Checkpoint: &row},
	}
	for name, data := range cases {
		tpl, err := template.New("").Funcs(funcMap).ParseFS(templatesFS, "templates/base.html", "templates/"+name+".html")
		if err != nil {
			t.Fatalf("%s: parse: %v", name, err)
		}
		var sb strings.Builder
		if err := tpl.ExecuteTemplate(io.MultiWriter(&sb), "base", data); err != nil {
			t.Errorf("%s: execute: %v", name, err)
		}
		if strings.Contains(sb.String(), "0xc") {
			t.Errorf("%s: a pointer leaked into the page", name)
		}
	}
}

func TestCheckpointHeadlineGrammar(t *testing.T) {
	ref := Checkpoint{Week: "2026-06-22", Snapshot: CheckpointSnapshot{WeightKg: 95.8, Sets: 40, Sessions: 3,
		Lifts: []CheckpointLift{{1, "Bench", 100}, {2, "Squat", 140}}}}
	cur := Checkpoint{Week: "2026-10-19", Snapshot: CheckpointSnapshot{WeightKg: 96.4, Sets: 40, Sessions: 3,
		Lifts: []CheckpointLift{{1, "Bench", 100.5}, {2, "Squat", 140}}}}
	if h := compareCheckpoints(cur, &ref).Headline; !strings.HasPrefix(h, "Holding: about as strong as at 95.8 kg") {
		t.Errorf("headline = %q", h)
	}
	cur.Snapshot.Lifts = []CheckpointLift{{1, "Bench", 110}, {2, "Squat", 150}}
	if h := compareCheckpoints(cur, &ref).Headline; !strings.HasPrefix(h, "Progressing: stronger than at") {
		t.Errorf("headline = %q", h)
	}
}
