package main

import (
	"math"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func near(a, b float64) bool { return math.Abs(a-b) < 1e-6 }

func TestThresholdsAtInterpolatesAndClamps(t *testing.T) {
	rows := [][6]float64{{60, 10, 20, 30, 40, 50}, {80, 20, 40, 60, 80, 100}}
	if got := thresholdsAt(rows, 70); !near(got[0], 15) || !near(got[4], 75) {
		t.Errorf("halfway between rows: got %v", got)
	}
	if got := thresholdsAt(rows, 40); !near(got[2], 30) {
		t.Errorf("below the table: want the first row, got %v", got)
	}
	if got := thresholdsAt(rows, 150); !near(got[2], 60) {
		t.Errorf("above the table: want the last row, got %v", got)
	}
}

func TestLevelOfAndBack(t *testing.T) {
	th := []float64{50, 70, 100, 130, 160}
	for _, c := range []struct{ kg, level float64 }{
		{25, 0.5}, {50, 1}, {60, 1.5}, {100, 3}, {115, 3.5}, {160, 5}, {175, 5.5},
	} {
		if got := levelOf(c.kg, th); !near(got, c.level) {
			t.Errorf("levelOf(%v) = %v, want %v", c.kg, got, c.level)
		}
		if got := weightAtLevel(c.level, th); !near(got, c.kg) {
			t.Errorf("weightAtLevel(%v) = %v, want %v", c.level, got, c.kg)
		}
	}
	if got := levelOf(500, th); got != 5.5 {
		t.Errorf("far above Elite is capped at 5.5, got %v", got)
	}
}

var focusNow = time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)

func focusExercises() []WorkoutExercise {
	return []WorkoutExercise{
		{ID: 73, Name: "Bench press", Muscles: []string{"Chest"}},
		{ID: 355, Name: "Lat pulldown", Muscles: []string{"Lats"}},
		{ID: 371, Name: "Leg press", Muscles: []string{"Hamstrings", "Calves", "Glutes", "Quads"}}, // as wger tags it
		{ID: 94, Name: "SZ curl", Muscles: []string{"Biceps"}},
		{ID: 1452, Name: "High-incline smith press", Muscles: []string{"Chest"}},
	}
}

func focusBody() []BodyMeasurement {
	return []BodyMeasurement{
		{MeasuredAt: focusNow.AddDate(0, 0, -40), Weight: 95}, // before the window of the median
		{MeasuredAt: focusNow.AddDate(0, 0, -3), Weight: 79},
		{MeasuredAt: focusNow.AddDate(0, 0, -2), Weight: 80},
		{MeasuredAt: focusNow.AddDate(0, 0, -1), Weight: 81},
	}
}

// At 80 kg (male): bench Intermediate is 98, lat pulldown 85, EZ curl 46, sled leg press Novice 162 and
// Intermediate 230. Single reps, so the e1RM is the weight.
func balancedButLegs(legSets int) []WorkoutLogEntry {
	b := &logBuilder{}
	b.add("2026-12-01", 73, 98, 1).add("2026-12-01", 355, 85, 1).add("2026-12-01", 94, 46, 1)
	for i := 0; i < legSets; i++ {
		b.add("2026-11-20", 371, 162, 1)
	}
	b.add("2026-12-02", 1452, 40, 6)
	return b.entries
}

func groupNamed(t *testing.T, r FocusReport, name string) FocusGroup {
	t.Helper()
	for _, g := range r.Groups {
		if g.Name == name {
			return g
		}
	}
	t.Fatalf("no group %q in %+v", name, r.Groups)
	return FocusGroup{}
}

func TestFocusFindsTheLaggingGroup(t *testing.T) {
	r := computeFocus(focusNow, "male", focusBody(), balancedButLegs(4), focusExercises(), nil)
	if r.Problem != "" {
		t.Fatal(r.Problem)
	}
	if r.BodyweightKg != 80 {
		t.Errorf("bodyweight: want the median of the last two weeks, 80, got %v", r.BodyweightKg)
	}
	if !near(r.Overall, 3) {
		t.Errorf("overall level: want 3 (median of 3, 3, 3, 2, 2), got %v", r.Overall)
	}
	// The leg press scores its prime movers only; its other wger tags count its sets
	if r.Groups[0].Name != "Glutes" || r.Groups[1].Name != "Quads" || r.Groups[1].Status != "focus" ||
		r.Groups[2].Status == "focus" {
		t.Fatalf("Glutes and Quads (by name on a tie) should be the only focus groups, got %+v", r.Groups[:3])
	}
	for _, name := range []string{"Calves (gastrocnemius)", "Hamstrings"} {
		if g := groupNamed(t, r, name); g.HasLevel || g.Status != "unscored" || g.SetsPerWeek != 1 {
			t.Errorf("%s: want its leg press sets counted but no level, got %+v", name, g)
		}
	}
	quads := r.Groups[1]
	if !near(quads.Lag, 1) || quads.SetsPerWeek != 1 {
		t.Errorf("Quads: want a lag of 1 level on 1 set a week, got %+v", quads)
	}
	if !strings.Contains(quads.Advice, "10+ hard sets") {
		t.Errorf("few sets: the advice is more volume, got %q", quads.Advice)
	}
	if lp := quads.Lifts[0]; lp.Expected != 230 {
		t.Errorf("leg press expected at Intermediate: want 230, got %v", lp.Expected)
	}
	if s := groupNamed(t, r, "Chest").Status; s != "balanced" {
		t.Errorf("Chest is at the overall level, got %s", s)
	}
	if len(r.Unmapped) != 1 || r.Unmapped[0] != "High-incline smith press" {
		t.Errorf("the smith press has no standard, got %v", r.Unmapped)
	}
}

func TestFocusWithEnoughVolumeAdvisesOrder(t *testing.T) {
	r := computeFocus(focusNow, "male", focusBody(), balancedButLegs(40), focusExercises(), nil)
	quads := groupNamed(t, r, "Quads")
	if quads.SetsPerWeek != 10 || !strings.Contains(quads.Advice, "first in the session") {
		t.Errorf("10 sets a week: the advice is exercise order, got %+v", quads)
	}
}

func TestFocusUsesTheLevelsOfTheSex(t *testing.T) {
	r := computeFocus(focusNow, "female", focusBody(), balancedButLegs(4), focusExercises(), nil)
	if r.Problem != "" {
		t.Fatal(r.Problem)
	}
	// Female standards are lower, so the same lifts rank higher
	if r.Overall <= 3 {
		t.Errorf("female standards: want a level above 3 for the same lifts, got %v", r.Overall)
	}
}

func TestFocusIgnoresOldSetsAndPrefersSetsUpTo12Reps(t *testing.T) {
	b := &logBuilder{}
	b.entries = balancedButLegs(4)
	b.add("2026-09-01", 371, 300, 1) // older than 8 weeks
	b.add("2026-12-01", 94, 40, 20)  // 20 reps: e1RM 66.7, ignored next to the single at 46
	r := computeFocus(focusNow, "male", focusBody(), b.entries, focusExercises(), nil)
	if lp := groupNamed(t, r, "Quads").Lifts[0]; lp.E1RM != 162 {
		t.Errorf("leg press: the old 300 must not count, got %v", lp.E1RM)
	}
	if curl := groupNamed(t, r, "Biceps").Lifts[0]; curl.E1RM != 46 || curl.HighReps {
		t.Errorf("curl: want the single at 46, got %+v", curl)
	}

	// Without low-rep sets the high-rep estimate is used and marked
	b = &logBuilder{}
	b.entries = balancedButLegs(4)
	for i := range b.entries {
		if b.entries[i].ExerciseID == 94 {
			b.entries[i] = WorkoutLogEntry{Date: "2026-12-01", ExerciseID: 94, Weight: 30, Repetitions: 16}
		}
	}
	r = computeFocus(focusNow, "male", focusBody(), b.entries, focusExercises(), nil)
	if curl := groupNamed(t, r, "Biceps").Lifts[0]; !curl.HighReps || curl.E1RM != 45 {
		t.Errorf("curl from 30 × 16: want a rough e1RM of 45, got %+v", curl)
	}
}

func TestFocusExplainsWhatIsMissing(t *testing.T) {
	if r := computeFocus(focusNow, "", focusBody(), balancedButLegs(4), focusExercises(), nil); !strings.Contains(r.Problem, "settings page") {
		t.Errorf("without sex: got %q", r.Problem)
	}
	if r := computeFocus(focusNow, "male", nil, balancedButLegs(4), focusExercises(), nil); !strings.Contains(r.Problem, "weigh-in") {
		t.Errorf("without bodyweight: got %q", r.Problem)
	}
	few := (&logBuilder{}).add("2026-12-01", 73, 98, 1).add("2026-12-01", 355, 85, 1).entries
	if r := computeFocus(focusNow, "male", focusBody(), few, focusExercises(), nil); !strings.Contains(r.Problem, "Too few") {
		t.Errorf("two groups: got %q", r.Problem)
	}
}

func TestFocusStandardsAreComplete(t *testing.T) {
	for id, slug := range focusExerciseStandards {
		s, ok := strengthStandards[slug]
		if !ok {
			t.Errorf("exercise %d maps to unknown standard %q", id, slug)
			continue
		}
		for _, rows := range [][][6]float64{s.Male, s.Female} {
			if len(rows) < 2 {
				t.Errorf("%s: table too short", slug)
			}
			for i, r := range rows {
				if i > 0 && r[0] <= rows[i-1][0] {
					t.Errorf("%s: bodyweights not ascending at %v", slug, r[0])
				}
				for j := 2; j < 6; j++ {
					if r[j] < r[j-1] {
						t.Errorf("%s: levels not ascending at %v kg", slug, r[0])
					}
				}
			}
		}
	}
}

func TestFocusPageRenders(t *testing.T) {
	for _, r := range []focusPageData{
		focusPage(focusNow, "male", focusBody(), balancedButLegs(4), focusExercises(), nil),
		focusPage(focusNow, "", nil, nil, nil, nil),
	} {
		rec := httptest.NewRecorder()
		renderTemplate(rec, "focus", r)
		body := rec.Body.String()
		if rec.Code != 200 || !strings.Contains(body, "How to read it") {
			t.Fatalf("page did not render (status %d): %s", rec.Code, body)
		}
		if r.Problem == "" && (!strings.Contains(body, "Quads") || !strings.Contains(body, `href="/help/references#ref-41"`) ||
			!strings.Contains(body, "230.0 kg")) {
			t.Errorf("focus card, reference link or expected leg press missing:\n%s", body)
		}
		if r.Problem != "" && !strings.Contains(body, `href="/settings"`) {
			t.Errorf("the problem is not shown:\n%s", body)
		}
	}
}

func TestFocusHalvesTwoDumbbellLifts(t *testing.T) {
	ex := append(focusExercises(), WorkoutExercise{ID: 272, Name: "Hammer curl", Muscles: []string{"Biceps"}})
	b := &logBuilder{}
	b.entries = balancedButLegs(4)
	b.add("2026-12-01", 272, 48, 1) // two 24 kg dumbbells; Intermediate hammer curl at 80 kg is 24 per dumbbell
	r := computeFocus(focusNow, "male", focusBody(), b.entries, ex, nil)
	var hammer FocusLift
	for _, l := range groupNamed(t, r, "Biceps").Lifts {
		if l.ExerciseID == 272 {
			hammer = l
		}
	}
	if hammer.E1RM != 24 || !near(hammer.Level, 3) || hammer.Note == "" {
		t.Errorf("hammer curl: want 24 kg per dumbbell at level 3 with a note, got %+v", hammer)
	}
}

func TestFocusScoresAssistedDipsOnTheWorkingLoad(t *testing.T) {
	ex := append(focusExercises(), WorkoutExercise{ID: 194, Name: "Dips", Muscles: []string{"Triceps", "Chest"}})
	b := &logBuilder{}
	b.entries = balancedButLegs(4)
	// Entries come converted by applyLoads: 80 kg bodyweight − 0 assistance = 80 kg, 20 reps
	b.add("2026-12-01", 194, 80, 12)
	r := computeFocus(focusNow, "male", focusBody(), b.entries, ex, map[int]bool{194: true})
	dips := groupNamed(t, r, "Triceps").Lifts[0]
	// At 80 kg the dip standard is 3/10/20/31/42 reps; 12 reps lie between Novice (10) and Intermediate (20)
	want := 80 * (1 + 11.0/30)
	if dips.E1RM != float64(int(want*10+0.5))/10 || dips.Level <= 2 || dips.Level >= 3 {
		t.Errorf("dips: want an e1RM of %.1f between Novice and Intermediate, got %+v", want, dips)
	}
	if dips.Thresholds[2] != 131 { // rounded on the page
		t.Errorf("Intermediate is 20 reps at bodyweight, %.0f kg, got %v", 80*(1+19.0/30), dips.Thresholds)
	}

	// Not assisted: the logged weight is added to the bodyweight
	r = computeFocus(focusNow, "male", focusBody(), b.entries, ex, nil)
	if dips := groupNamed(t, r, "Triceps").Lifts[0]; dips.E1RM <= 160*(1+11.0/30)-0.1 {
		t.Errorf("weighted dips: want (80 + 80) kg × Epley, got %+v", dips)
	}
}

func TestLevelOfWithEqualThresholds(t *testing.T) {
	th := []float64{58, 58, 70, 80, 90} // female pull-ups at low bodyweight: "< 1" rep for Beginner and Novice
	if got := levelOf(60, th); got < 2 || got >= 3 || math.IsNaN(got) {
		t.Errorf("between Novice and Intermediate, got %v", got)
	}
}

func TestFocusAsOfIgnoresLaterSetsAndWeighIns(t *testing.T) {
	asOf := time.Date(2026, 11, 22, 0, 0, 0, 0, time.UTC)
	body := []BodyMeasurement{
		{MeasuredAt: time.Date(2026, 11, 20, 7, 0, 0, 0, time.UTC), Weight: 80},
		{MeasuredAt: time.Date(2026, 11, 23, 7, 0, 0, 0, time.UTC), Weight: 95}, // the day after: doesn't count
	}
	b := &logBuilder{}
	b.add("2026-11-20", 73, 98, 1).add("2026-11-20", 355, 85, 1).add("2026-11-20", 94, 46, 1).add("2026-11-20", 371, 162, 1)
	b.add("2026-11-22", 371, 162, 1) // the day itself counts
	b.add("2026-11-23", 371, 400, 1) // the day after doesn't
	r := computeFocus(asOf, "male", body, b.entries, focusExercises(), nil)
	if r.BodyweightKg != 80 {
		t.Errorf("bodyweight as of the date: want 80, got %v", r.BodyweightKg)
	}
	if lp := groupNamed(t, r, "Quads").Lifts[0]; lp.E1RM != 162 {
		t.Errorf("leg press: the 400 logged after the date must not count, got %v", lp.E1RM)
	}
	if q := groupNamed(t, r, "Quads"); q.SetsPerWeek != 0.5 {
		t.Errorf("Quads sets: want 2 sets up to the date = 0.5/week, got %v", q.SetsPerWeek)
	}
}

func TestFocusTimelineIsWeeklyUpToNow(t *testing.T) {
	b := &logBuilder{}
	b.add("2026-11-04", 73, 98, 1).add("2026-11-04", 355, 85, 1).add("2026-11-04", 94, 46, 1).add("2026-11-04", 371, 162, 1)
	tl := focusTimeline(focusNow, "male", focusBody(), b.entries, focusExercises(), nil)
	var dates []string
	for _, s := range tl {
		dates = append(dates, s.Date)
	}
	want := []string{"2026-11-08", "2026-11-15", "2026-11-22", "2026-11-29", "2026-12-04"}
	if strings.Join(dates, " ") != strings.Join(want, " ") {
		t.Fatalf("want the Sundays from the first logged week, then today: %v, got %v", want, dates)
	}
	now := computeFocus(focusNow, "male", focusBody(), b.entries, focusExercises(), nil)
	if last := tl[len(tl)-1]; last.Overall != round2(now.Overall) || len(last.Groups) != len(now.Groups) {
		t.Errorf("the last point is the report as of now, got %+v", last)
	}
	// focusBody's weigh-ins start on 2026-11-03, so every point has a bodyweight
	if tl[0].Problem != "" || tl[0].Groups[0].Tone == "" {
		t.Errorf("first point: want groups with tones, got %+v", tl[0])
	}
}

func TestFocusPageHasTimelineAndPastGroups(t *testing.T) {
	ex := append(focusExercises(), WorkoutExercise{ID: 659, Name: "Pushdown", Muscles: []string{"Triceps"}})
	b := &logBuilder{}
	// October: everything incl. triceps; triceps is older than the 8 weeks of now
	b.add("2026-10-05", 73, 98, 1).add("2026-10-05", 355, 85, 1).add("2026-10-05", 94, 46, 1).add("2026-10-05", 659, 56, 1)
	b.entries = append(b.entries, balancedButLegs(4)...)
	body := append(focusBody(), BodyMeasurement{MeasuredAt: time.Date(2026, 10, 1, 7, 0, 0, 0, time.UTC), Weight: 80})
	d := focusPage(focusNow, "male", body, b.entries, ex, nil)
	var triceps *FocusGroup
	for i := range d.Cards {
		if d.Cards[i].Name == "Triceps" {
			triceps = &d.Cards[i]
		}
	}
	if triceps == nil || triceps.Status != "absent" {
		t.Fatalf("Triceps exists only in the past: want a hidden card, got %+v", d.Cards)
	}
	rec := httptest.NewRecorder()
	renderTemplate(rec, "focus", d)
	body2 := rec.Body.String()
	for _, want := range []string{`id="tl-range"`, `const timeline = [`, `"date":"2026-10-11"`, `data-group="Triceps" hidden`} {
		if !strings.Contains(body2, want) {
			t.Errorf("page lacks %s", want)
		}
	}
	if d := focusPage(focusNow, "", nil, nil, nil, nil); d.Timeline != nil || strings.Contains(renderFocus(d), "tl-range") {
		t.Errorf("without sex there is nothing to scrub")
	}
}

func renderFocus(d focusPageData) string {
	rec := httptest.NewRecorder()
	renderTemplate(rec, "focus", d)
	return rec.Body.String()
}

func TestFocusRoughEstimatesCountOnlyWithoutBetterOnes(t *testing.T) {
	ex := append(focusExercises(), WorkoutExercise{ID: 81, Name: "DB row", Muscles: []string{"Lats"}})
	b := &logBuilder{}
	b.entries = balancedButLegs(4)  // lat pulldown at Intermediate (level 3), from a single
	b.add("2026-12-01", 81, 10, 20) // 10 kg × 20: a rough dumbbell-row estimate, far below
	r := computeFocus(focusNow, "male", focusBody(), b.entries, ex, nil)
	lats := groupNamed(t, r, "Lats")
	if !near(lats.Level, 3) {
		t.Errorf("Lats: the rough row must not pull the level below 3, got %v", lats.Level)
	}
	var row FocusLift
	for _, l := range lats.Lifts {
		if l.ExerciseID == 81 {
			row = l
		}
	}
	if !row.HighReps || !row.Ignored {
		t.Errorf("the row should be listed as rough and not counted, got %+v", row)
	}

	// A group with only rough estimates keeps them
	b = &logBuilder{}
	for _, e := range balancedButLegs(4) {
		if e.ExerciseID != 355 {
			b.entries = append(b.entries, e)
		}
	}
	b.add("2026-12-01", 81, 10, 20)
	r = computeFocus(focusNow, "male", focusBody(), b.entries, ex, nil)
	if lats := groupNamed(t, r, "Lats"); !lats.HasLevel || lats.Lifts[0].Ignored || lats.Level >= 1 {
		t.Errorf("only rough: want its low level counted, got %+v", lats)
	}
}

// Dips logged with wger's Body Weight unit arrive as bodyweight + added weight (applyLoads):
// focus must not add the bodyweight a second time
func TestFocusBodyweightUnitDipsCountBodyweightOnce(t *testing.T) {
	ex := append(focusExercises(), WorkoutExercise{ID: 194, Name: "Dips", Muscles: []string{"Triceps", "Chest"}})
	b := &logBuilder{}
	b.entries = balancedButLegs(4)
	b.entries = append(b.entries, WorkoutLogEntry{Date: "2026-12-01", ExerciseID: 194, Weight: 10, Repetitions: 1, Bodyweight: true})
	b.entries = applyLoads(b.entries, focusBody(), nil)
	r := computeFocus(focusNow, "male", focusBody(), b.entries, ex, nil)
	if dips := groupNamed(t, r, "Triceps").Lifts[0]; dips.E1RM != 89 {
		t.Errorf("79 kg bodyweight that day + 10 kg × 1: want 89, got %v", dips.E1RM)
	}
}
