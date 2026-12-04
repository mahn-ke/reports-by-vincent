package main

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
)

// log builds the sets of one exercise on one day, in order.
type logBuilder struct{ entries []WorkoutLogEntry }

func (b *logBuilder) add(date string, ex int, weight float64, reps ...int) *logBuilder {
	for _, r := range reps {
		b.entries = append(b.entries, WorkoutLogEntry{Date: date, ExerciseID: ex, Weight: weight, Repetitions: r})
	}
	return b
}

func planWithSets(name string, dayID int, sets map[int][][2]int) WorkoutPlanDay {
	p := WorkoutPlanDay{DayID: dayID, Name: name}
	for ex, cfgs := range sets {
		p.ExerciseIDs = append(p.ExerciseIDs, ex)
		e := PlanEntry{SlotEntryID: ex * 10, ExerciseID: ex}
		for _, c := range cfgs {
			e.Sets = append(e.Sets, struct {
				Iteration int `json:"iteration"`
				Value     int `json:"value"`
			}{c[0], c[1]})
		}
		p.Entries = append(p.Entries, e)
	}
	return p
}

func exerciseOn(t *testing.T, days []CalendarDay, date, name string) CalendarExercise {
	t.Helper()
	for _, d := range days {
		if d.Date != date {
			continue
		}
		for _, e := range d.Exercises {
			if e.Name == name {
				return e
			}
		}
	}
	t.Fatalf("%s not found on %s", name, date)
	return CalendarExercise{}
}

// Cases from the app's own tests (test/features/routines/progressive_overload_test.dart): doing
// what the app suggests must count as overload here.
func TestMatchesAppSuggestions(t *testing.T) {
	exercises := []WorkoutExercise{
		{ID: 94, Name: "Biceps Curls", Muscles: []string{"Biceps"}},
		{ID: 1627, Name: "Pec deck rear delt fly", Category: "Shoulders"},
		{ID: 167, Name: "Crunches", Muscles: []string{"Abs"}},
	}
	b := &logBuilder{}
	// biceps: an extra set beyond the 4 planned is not part of the baseline:
	// 17.5×6 + 3 × 22.5×6 = 510 (not 615); the app suggests 22.5 × 6,6,6,5 = 517.5
	b.add("2026-11-10", 94, 17.5, 6).add("2026-11-10", 94, 22.5, 6, 6, 6).add("2026-11-10", 94, 17.5, 6)
	b.add("2026-11-17", 94, 22.5, 6, 6, 6, 5)
	// pec deck: 4×8 @ 33 = 1056; the app suggests 40 × 7,7,7,6 = 1080
	b.add("2026-11-10", 1627, 33, 8, 8, 8, 8)
	b.add("2026-11-17", 1627, 40, 7, 7, 7, 6)
	// bodyweight: volume are the repetitions, 15,12 = 27; one more rep = 28
	b.add("2026-11-10", 167, 0, 15, 12)
	b.add("2026-11-17", 167, 0, 15, 13)

	plan := planWithSets("Pull", 4, map[int][][2]int{94: {{1, 4}}, 1627: {{1, 4}}, 167: {{1, 2}}})
	days := buildCalendar(b.entries, exercises, nil, []WorkoutPlanDay{plan})

	biceps := exerciseOn(t, days, "2026-11-17", "Biceps Curls")
	if biceps.Baseline == nil || *biceps.Baseline != 510 || biceps.BaselineSets != 4 || biceps.Volume != 517.5 || biceps.Status != statusUp {
		t.Errorf("biceps = %+v (baseline %v), want 517.5 vs 510 over 4 planned sets: up", biceps, deref(biceps.Baseline))
	}
	// The breakdown gets the baseline sets (first 4 planned) and today's sets, in order.
	if len(biceps.PreviousSets) != 4 || biceps.PreviousSets[0] != (LoggedSet{17.5, 6}) || biceps.PreviousSets[3] != (LoggedSet{22.5, 6}) ||
		len(biceps.CurrentSets) != 4 || biceps.CurrentSets[3] != (LoggedSet{22.5, 5}) {
		t.Errorf("biceps sets: previous %v current %v", biceps.PreviousSets, biceps.CurrentSets)
	}
	if pec := exerciseOn(t, days, "2026-11-17", "Pec deck rear delt fly"); *pec.Baseline != 1056 || pec.Volume != 1080 || pec.Status != statusUp {
		t.Errorf("pec deck = %+v", pec)
	}
	if abs := exerciseOn(t, days, "2026-11-17", "Crunches"); *abs.Baseline != 27 || abs.Volume != 28 || abs.Status != statusUp {
		t.Errorf("crunches = %+v", abs)
	}
	if last := days[len(days)-1]; last.Status != statusUp || last.GroupsUp != 3 || last.GroupsTotal != 3 {
		t.Errorf("day = %s with %d/%d groups, want up 3/3", last.Status, last.GroupsUp, last.GroupsTotal)
	}

	// Without a planned set count the whole last session is the baseline (615), as in the app.
	days = buildCalendar(b.entries, exercises, nil, nil)
	if biceps := exerciseOn(t, days, "2026-11-17", "Biceps Curls"); *biceps.Baseline != 615 || biceps.Status != statusDown {
		t.Errorf("without plan: biceps baseline %v status %s, want 615 down", deref(biceps.Baseline), biceps.Status)
	}
}

func deref(f *float64) any {
	if f == nil {
		return nil
	}
	return *f
}

func TestStrictlyMoreAndEqual(t *testing.T) {
	ex := []WorkoutExercise{{ID: 1, Name: "Bench", Muscles: []string{"Chest"}}}
	b := (&logBuilder{}).add("2026-11-01", 1, 60, 10, 10).add("2026-11-08", 1, 60, 10, 10).add("2026-11-15", 1, 60, 10, 9)
	days := buildCalendar(b.entries, ex, nil, nil)
	want := []string{statusFirst, statusSame, statusDown}
	for i, w := range want {
		if days[i].Status != w {
			t.Errorf("%s: %s, want %s", days[i].Date, days[i].Status, w)
		}
	}
}

// Every exercise counts towards each of its primary muscles; the day is green when every group
// was overloaded, yellow when at least half were, red when fewer than half.
func TestMuscleGroupDayStatus(t *testing.T) {
	ex := []WorkoutExercise{
		{ID: 1, Name: "Row", Muscles: []string{"Lats"}},
		{ID: 2, Name: "Curl", Muscles: []string{"Biceps"}},
		{ID: 3, Name: "Rear delt", Category: "Shoulders"}, // no muscles in wger: its category
		{ID: 4, Name: "Pull-up", Muscles: []string{"Lats", "Biceps"}},
	}
	base := func() *logBuilder {
		return (&logBuilder{}).add("2026-11-01", 1, 50, 10).add("2026-11-01", 2, 20, 10).add("2026-11-01", 3, 10, 10)
	}
	cases := []struct {
		name      string
		row, curl int
		delt      int
		want      string
		up, total int
	}{
		{"all three groups up", 11, 11, 11, statusUp, 3, 3},
		{"two of three up", 11, 11, 9, statusPartial, 2, 3},
		{"one of three up", 11, 9, 9, statusDown, 1, 3},
		{"all identical", 10, 10, 10, statusSame, 0, 3},
		{"one up, rest identical", 11, 10, 10, statusDown, 1, 3},
	}
	for _, c := range cases {
		b := base().add("2026-11-08", 1, 50, c.row).add("2026-11-08", 2, 20, c.curl).add("2026-11-08", 3, 10, c.delt)
		days := buildCalendar(b.entries, ex, nil, nil)
		d := days[1]
		if d.Status != c.want || d.GroupsUp != c.up || d.GroupsTotal != c.total {
			t.Errorf("%s: %s %d/%d, want %s %d/%d", c.name, d.Status, d.GroupsUp, d.GroupsTotal, c.want, c.up, c.total)
		}
	}

	// A compound exercise adds to every one of its muscles: Lats and Biceps both get the pull-up.
	b := (&logBuilder{}).add("2026-11-01", 4, 0, 8).add("2026-11-08", 4, 0, 9)
	d := buildCalendar(b.entries, ex, nil, nil)[1]
	if d.GroupsTotal != 2 || d.Status != statusUp || d.Groups[0].Name != "Lats" || d.Groups[1].Name != "Biceps" {
		t.Errorf("pull-up groups = %+v, status %s", d.Groups, d.Status)
	}
}

func TestPlannedSetsByIteration(t *testing.T) {
	p := planWithSets("Pull", 4, map[int][][2]int{94: {{1, 4}, {3, 5}}, 158: {{2, 6}}})
	for _, c := range []struct{ ex, it, want int }{
		{94, 1, 4}, {94, 2, 4}, {94, 3, 5}, {94, 9, 5},
		{158, 1, 6}, // only a later config: the earliest one applies
		{158, 2, 6},
	} {
		if got := plannedSets(&p, c.ex, c.it); got == nil || *got != c.want {
			t.Errorf("exercise %d iteration %d: %v, want %d", c.ex, c.it, got, c.want)
		}
	}
	if got := plannedSets(&p, 999, 1); got != nil {
		t.Errorf("unplanned exercise: %v, want nil", *got)
	}

	// The iteration is the number of times the plan day was trained: 4 sets planned on the first
	// two visits, 5 from the third on.
	ex := []WorkoutExercise{{ID: 94, Name: "Curl", Muscles: []string{"Biceps"}}, {ID: 158, Name: "Pulldown", Muscles: []string{"Lats"}}}
	b := &logBuilder{}
	for _, date := range []string{"2026-11-01", "2026-11-08", "2026-11-15"} {
		b.add(date, 94, 20, 10, 10, 10, 10, 10).add(date, 158, 50, 10)
	}
	days := buildCalendar(b.entries, ex, nil, []WorkoutPlanDay{p})
	if c := exerciseOn(t, days, "2026-11-08", "Curl"); c.PlannedSets == nil || *c.PlannedSets != 4 || c.BaselineSets != 4 {
		t.Errorf("visit 2: %+v", c)
	}
	if c := exerciseOn(t, days, "2026-11-15", "Curl"); c.PlannedSets == nil || *c.PlannedSets != 5 || c.BaselineSets != 5 || days[2].Iteration != 3 {
		t.Errorf("visit 3: %+v (iteration %d)", c, days[2].Iteration)
	}
}

// Real case from 2026-11-22: a pull workout logged into a session wger attached to "Legs" is
// labelled Pull; each exercise is compared with its own previous session.
func TestRealPullDayLabelAndBaselines(t *testing.T) {
	ex := []WorkoutExercise{
		{ID: 94, Name: "Biceps Curls With SZ-bar", Category: "Arms", Muscles: []string{"Biceps"}},
		{ID: 158, Name: "Close-grip Lat Pull Down", Category: "Back", Muscles: []string{"Lats"}},
		{ID: 989, Name: "Bulgarian split squats right", Category: "Legs", Muscles: []string{"Glutes", "Quads"}},
	}
	plans := []WorkoutPlanDay{
		planWithSets("Legs", 2, map[int][][2]int{989: {{1, 5}}}),
		planWithSets("Pull", 4, map[int][][2]int{94: {{1, 4}}, 158: {{1, 6}}}),
	}
	legs := "01a20066-0000-4000-8000-000000000000"
	b := (&logBuilder{}).add("2026-11-16", 989, 20, 10, 10, 10, 10, 10).
		add("2026-11-17", 94, 25, 6, 6, 6, 6).add("2026-11-17", 158, 65, 6, 6, 6, 6, 6, 6)
	b.add("2026-11-22", 94, 25, 6, 6, 6, 7).add("2026-11-22", 158, 67.5, 6, 6, 6, 6, 6, 6)
	for i := range b.entries {
		if b.entries[i].Date == "2026-11-22" {
			b.entries[i].SessionID = strp(legs)
		}
	}
	days := buildCalendar(b.entries, ex, []WorkoutSession{{ID: legs, Date: "2026-11-22", DayName: "Legs"}}, plans)
	last := days[len(days)-1]
	if last.Type != dayPull || last.PlanDay != "Pull" || last.Status != statusUp || last.GroupsTotal != 2 {
		t.Errorf("2026-11-22 = %s (%s) %s %d/%d, want pull, up 2/2", last.Type, last.PlanDay, last.Status, last.GroupsUp, last.GroupsTotal)
	}
	if c := exerciseOn(t, days, "2026-11-22", "Biceps Curls With SZ-bar"); c.PrevDate != "2026-11-17" {
		t.Errorf("curls compared with %s, want 2026-11-17", c.PrevDate)
	}
}

func TestFirstDayHasEmptyListsNotNull(t *testing.T) {
	days := buildCalendar([]WorkoutLogEntry{{Date: "2026-11-01", ExerciseID: 1, Weight: 10, Repetitions: 5}},
		[]WorkoutExercise{{ID: 1, Name: "Row", Muscles: []string{"Lats"}}}, nil, nil)
	j, _ := json.Marshal(days[0])
	if strings.Contains(string(j), "null") {
		t.Errorf("first day JSON contains null: %s", j)
	}
}

// Every muscle group hit is listed; groups without a previous session are "first" and don't count.
func TestGroupsHitIncludeFirstTime(t *testing.T) {
	ex := []WorkoutExercise{
		{ID: 1, Name: "Row", Muscles: []string{"Lats"}},
		{ID: 2, Name: "Curl", Muscles: []string{"Biceps"}},
		{ID: 3, Name: "Chin-up", Muscles: []string{"Lats", "Biceps"}},
	}
	b := (&logBuilder{}).add("2026-11-01", 1, 50, 10).
		add("2026-11-08", 1, 50, 11).add("2026-11-08", 2, 20, 10).add("2026-11-08", 3, 0, 8)
	d := buildCalendar(b.entries, ex, nil, nil)[1]
	got := map[string]CalendarGroup{}
	for _, g := range d.Groups {
		got[g.Name] = g
	}
	if len(d.Groups) != 2 || got["Lats"].Status != statusUp || got["Biceps"].Status != statusFirst {
		t.Fatalf("groups = %+v", d.Groups)
	}
	// Lats compares only the row (the chin-up is new): 550 vs 500.
	if got["Lats"].Volume != 550 || got["Lats"].Baseline != 500 {
		t.Errorf("lats = %+v, want 550 vs 500 (new chin-up left out)", got["Lats"])
	}
	// Biceps has nothing to compare: shows what was done (curl 200 + chin-up 8 reps).
	if got["Biceps"].Volume != 208 {
		t.Errorf("biceps volume = %v, want 208", got["Biceps"].Volume)
	}
	if d.GroupsTotal != 1 || d.GroupsUp != 1 || d.Status != statusUp {
		t.Errorf("day = %s %d/%d, want up 1/1 (first-time groups don't count)", d.Status, d.GroupsUp, d.GroupsTotal)
	}
}

// A programme switch: the first session of each plan day of the new routine is compared per muscle
// group with the most similar day of the previous routine, not each exercise with its own last
// time. The second session of a day is back to the usual per-exercise comparison.
func TestProgrammeSwitchComparesMuscleGroups(t *testing.T) {
	exercises := []WorkoutExercise{
		{ID: 379, Name: "Chest Press", Muscles: []string{"Chest"}},
		{ID: 1352, Name: "Lateral Raise", Muscles: []string{"Shoulders"}},
		{ID: 158, Name: "Lat Pulldown", Muscles: []string{"Lats"}},
		{ID: 543, Name: "Shoulder Press", Muscles: []string{"Shoulders"}},
		{ID: 323, Name: "Cable Cross-over", Muscles: []string{"Chest"}},
		{ID: 1417, Name: "Half-Kneeling Pulldown", Muscles: []string{"Lats"}},
		{ID: 194, Name: "Dips", Muscles: []string{"Triceps"}},
	}
	plan := func(routine int, name string, dayID int, exs ...int) WorkoutPlanDay {
		sets := map[int][][2]int{}
		for _, e := range exs {
			sets[e] = [][2]int{{1, 2}}
		}
		p := planWithSets(name, dayID, sets)
		p.RoutineID = routine
		return p
	}
	plans := []WorkoutPlanDay{
		plan(2, "Push", 3, 379, 1352), plan(2, "Pull", 4, 158),
		plan(4, "Push", 11, 379, 543, 323), plan(4, "Pull", 12, 1417),
	}

	b := &logBuilder{}
	// Previous programme: heavy and few repetitions. Chest 1200, shoulders 160, lats 1440.
	b.add("2026-11-20", 379, 60, 5, 5, 5, 5).add("2026-11-20", 1352, 5, 8, 8, 8, 8)
	b.add("2026-11-22", 158, 60, 6, 6, 6, 6).add("2026-11-22", 194, 0, 10, 10)
	// New programme, push first: chest 960 + 375 = 1335, shoulders 360. The chest press alone is
	// below its own last time (960 vs 1200), the muscle group is not.
	b.add("2026-11-30", 379, 40, 12, 12).add("2026-11-30", 543, 15, 12, 12).add("2026-11-30", 323, 12.5, 15, 15)
	// Dips were last done on the pull day, which isn't the one compared: triceps is new today
	b.add("2026-11-30", 194, 0, 12, 12)
	// Pull for the first time: lats 2 × 12 × 50 = 1200 < 1440
	b.add("2026-12-02", 1417, 50, 12, 12)
	// Push again: no switch any more, each exercise against 2026-11-30
	b.add("2026-12-07", 379, 42.5, 12, 12).add("2026-12-07", 543, 15, 12, 12).add("2026-12-07", 323, 12.5, 15, 15)

	days := buildCalendar(b.entries, exercises, nil, plans)
	byDate := map[string]CalendarDay{}
	for _, d := range days {
		byDate[d.Date] = d
	}
	group := func(d CalendarDay, name string) CalendarGroup {
		for _, g := range d.Groups {
			if g.Name == name {
				return g
			}
		}
		t.Fatalf("%s: no group %s", d.Date, name)
		return CalendarGroup{}
	}

	push := byDate["2026-11-30"]
	if push.Switch == nil || push.Switch.FromDate != "2026-11-20" || push.Switch.FromPlanDay != "Push" || push.Switch.FromRoutine != 2 {
		t.Fatalf("first push day switch = %+v, want compared with the push day of 2026-11-20", push.Switch)
	}
	if g := group(push, "Chest"); g.Volume != 1335 || g.Baseline != 1200 || g.Status != statusUp {
		t.Errorf("chest = %+v, want 1335 vs 1200: up", g)
	}
	if g := group(push, "Shoulders"); g.Volume != 360 || g.Baseline != 160 || g.Status != statusUp {
		t.Errorf("shoulders = %+v, want 360 vs 160: up", g)
	}
	if g := group(push, "Triceps"); g.Status != statusFirst {
		t.Errorf("triceps = %+v, want first: not trained on the compared day", g)
	}
	if push.Status != statusUp || push.GroupsTotal != 2 {
		t.Errorf("first push day = %s over %d groups, want up over chest and shoulders", push.Status, push.GroupsTotal)
	}

	pull := byDate["2026-12-02"]
	if pull.Switch == nil || pull.Switch.FromDate != "2026-11-22" {
		t.Fatalf("first pull day switch = %+v, want compared with the pull day of 2026-11-22", pull.Switch)
	}
	if g := group(pull, "Lats"); g.Baseline != 1440 || g.Status != statusDown {
		t.Errorf("lats = %+v, want 1200 vs 1440: down", g)
	}

	again := byDate["2026-12-07"]
	if again.Switch != nil {
		t.Errorf("second push day is no switch: %+v", again.Switch)
	}
	if g := group(again, "Chest"); g.Baseline != 1335 || g.Volume != 1395 || g.Status != statusUp {
		t.Errorf("chest on the second push day = %+v, want 1395 vs 1335 per exercise", g)
	}
	if byDate["2026-11-22"].Switch != nil || byDate["2026-11-20"].Switch != nil {
		t.Error("days of the first routine are no switch")
	}
}

// Cardio and exercises training everything count towards no muscle group, as in the app.
func TestCatchAllExercisesCountTowardsNoGroup(t *testing.T) {
	rowing := WorkoutExercise{ID: 1, Category: cardioCategory, Muscles: []string{"Lats", "Quads"}}
	everything := WorkoutExercise{ID: 2, Muscles: []string{"Lats", "Quads", "Glutes", "Abs", "Calves"}}
	four := WorkoutExercise{ID: 3, Muscles: []string{"Lats", "Quads", "Glutes", "Abs"}}
	if got := muscleGroups(rowing); len(got) != 0 {
		t.Errorf("cardio groups = %v, want none", got)
	}
	if got := muscleGroups(everything); len(got) != 0 {
		t.Errorf("five-muscle groups = %v, want none", got)
	}
	if got := muscleGroups(four); len(got) != 4 {
		t.Errorf("four-muscle groups = %v, want all four", got)
	}
}

// The same hold after gaining weight is more: its volume is seconds × (bodyweight + added weight)
func TestTimedBodyweightHoldOverloadsWithBodyweight(t *testing.T) {
	ex := []WorkoutExercise{{ID: 458, Name: "Plank", Muscles: []string{"Abs"}}}
	body := []BodyMeasurement{weighIn("2026-11-01T07:00", 88), weighIn("2026-11-20T07:00", 92)}
	entries := applyLoads([]WorkoutLogEntry{
		{Date: "2026-11-10", ExerciseID: 458, Repetitions: 60, Timed: true, Bodyweight: true},
		{Date: "2026-11-24", ExerciseID: 458, Repetitions: 60, Timed: true, Bodyweight: true},
	}, body, nil)
	days := buildCalendar(entries, ex, nil, nil)
	plank := exerciseOn(t, days, "2026-11-24", "Plank")
	if plank.Status != statusUp || !plank.Timed || plank.Unit != "kg·s" || plank.Volume != 60*92 {
		t.Errorf("same 60 s at 92 instead of 88 kg: want up in kg·s with volume %d, got %+v", 60*92, plank)
	}
}

func TestCalfMusclesReadAsCalves(t *testing.T) {
	got := muscleGroups(WorkoutExercise{ID: 1, Muscles: []string{"Soleus", "Calves", "Quads"}})
	want := []string{"Calves (soleus)", "Calves (gastrocnemius)", "Quads"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("want %v, got %v", want, got)
	}
}

// Each exercise counts the same towards its group: a hold's large volume (seconds × bodyweight)
// must not hide that the other abs exercise dropped
func TestGroupVerdictAveragesItsExercises(t *testing.T) {
	ex := []WorkoutExercise{{ID: 458, Name: "Plank", Muscles: []string{"Abs"}}, {ID: 173, Name: "Cable crunch", Muscles: []string{"Abs"}}}
	b := &logBuilder{}
	b.add("2026-11-10", 458, 90, 60).add("2026-11-10", 173, 50, 10)
	b.add("2026-11-17", 458, 92, 60).add("2026-11-17", 173, 40, 10) // plank +2.2 % (+120), crunch −20 % (−100)
	for i := range b.entries {
		if b.entries[i].ExerciseID == 458 {
			b.entries[i].Timed = true
		}
	}
	days := buildCalendar(b.entries, ex, nil, nil)
	abs := days[1].Groups[0]
	if abs.Status != statusDown || abs.Change == nil || math.Abs(*abs.Change-(-8.89)) > 0.01 {
		t.Errorf("want Abs down by the average of +2.22 %% and −20 %% although the summed volume rose, got %+v (change %v)", abs, deref(abs.Change))
	}
	if days[1].Status != statusDown {
		t.Errorf("the day follows its only group, got %s", days[1].Status)
	}
}
