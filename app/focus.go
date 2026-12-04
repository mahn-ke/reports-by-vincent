package main

import (
	"math"
	"sort"
	"strconv"
	"time"
)

// Focus: which muscle groups lag behind the rest of your training.
//
// Each exercise with a strength standard (focus_standards.go) gets a level between 0 and 5 from its
// best estimated 1RM of the last focusStrengthWeeks weeks: 1 Beginner, 2 Novice, 3 Intermediate,
// 4 Advanced, 5 Elite at your bodyweight, linear in between, below Beginner as a fraction of it.
// A muscle group's level is the median level of its exercises (wger primary muscles, as everywhere
// else in reports), your overall level the median of the group levels, so every group weighs the
// same however many exercises train it.
//
// The comparison is with yourself, not with the population: a group lags when its level is below
// your overall level. "If you bench X you should leg press Y" is the leg press weight at the level
// your bench (and everything else) puts you at. The standards are crowd-sourced from Strength
// Level users (self-reported, skewed towards people who track their lifts), and machine and cable
// weights differ between gyms, so a lag below focusWatchLevels is treated as noise.
//
// Weekly hard sets per group (last focusVolumeWeeks weeks) are shown next to it: a lagging group
// below focusMinSets sets a week most likely needs more volume (Schoenfeld et al. 2017, ref. 23);
// one that already gets them needs to come first in the session instead (Simão et al. 2012,
// ref. 40).

const (
	focusStrengthWeeks = 8
	focusVolumeWeeks   = 4
	focusMinSets       = 10.0 // sets per muscle and week, the upper dose of Schoenfeld et al. 2017
	focusFocusLevels   = 0.5  // a lag of this many levels or more: focus
	focusWatchLevels   = 0.25 // a lag of this many levels or more: watch
	focusHighRepMax    = 20   // high-rep sets count towards the e1RM only without sets of up to 12 reps
	focusMinGroups     = 3    // fewer groups with a level say nothing about balance
	focusWeightDays    = 14   // bodyweight: median of the weigh-ins over this many days up to the latest
)

// focusStandardGroups are the muscle groups a standard measures: the prime movers that limit the
// lift, in wger's muscle names. wger's tags list every muscle involved (the leg press also tags
// hamstrings and calves), which is right for counting sets but would let one lift decide the level
// of a muscle it barely loads. Sets are still counted by wger's tags.
var focusStandardGroups = map[string][]string{
	"bench-press": {"Chest"}, "chest-press": {"Chest"}, "incline-bench-press": {"Chest"},
	"incline-dumbbell-bench-press": {"Chest"}, "dumbbell-floor-press": {"Chest"}, "dumbbell-fly": {"Chest"},
	"ez-bar-curl": {"Biceps"}, "preacher-curl": {"Biceps"}, "hammer-curl": {"Biceps"}, "dumbbell-curl": {"Biceps"},
	"tricep-pushdown": {"Triceps"}, "tricep-rope-pushdown": {"Triceps"}, "dumbbell-tricep-kickback": {"Triceps"},
	"dumbbell-tricep-extension": {"Triceps"},
	"close-grip-lat-pulldown":   {"Lats"}, "lat-pulldown": {"Lats"}, "dumbbell-row": {"Lats"}, "machine-row": {"Lats"},
	"seated-cable-row": {"Lats"}, "t-bar-row": {"Lats"}, "bent-over-row": {"Lats"}, "pendlay-row": {"Lats"},
	"cable-lateral-raise": {"Shoulders"}, "dumbbell-lateral-raise": {"Shoulders"}, "machine-reverse-fly": {"Shoulders"},
	"dumbbell-reverse-fly": {"Shoulders"}, "face-pull": {"Shoulders"}, "arnold-press": {"Shoulders"},
	"dumbbell-shoulder-press": {"Shoulders"}, "machine-shoulder-press": {"Shoulders"}, "shoulder-press": {"Shoulders"},
	"seated-calf-raise": {"Calves (soleus)"}, "sled-press-calf-raise": {"Calves (gastrocnemius)"},
	"cable-crunch":      {"Abs"},
	"romanian-deadlift": {"Hamstrings", "Glutes"}, "deadlift": {"Glutes", "Hamstrings"},
	"dumbbell-bulgarian-split-squat": {"Quads", "Glutes"}, "dumbbell-lunge": {"Quads", "Glutes"},
	"leg-extension": {"Quads"}, "seated-leg-curl": {"Hamstrings"}, "lying-leg-curl": {"Hamstrings"},
	"dips": {"Triceps", "Chest"}, "pull-ups": {"Lats"},
	"hack-squat": {"Quads"}, "sled-leg-press": {"Quads", "Glutes"}, "hip-thrust": {"Glutes"}, "front-squat": {"Quads"},
}

// focusTones are the Bootstrap colours of the statuses.
var focusTones = map[string]string{"focus": "danger", "watch": "warning", "balanced": "secondary", "ahead": "success", "unscored": "secondary"}

var focusLevelNames = []string{"Untrained", "Beginner", "Novice", "Intermediate", "Advanced", "Elite"}

// FocusLift is one exercise placed on its standard.
type FocusLift struct {
	ExerciseID int
	Name       string
	Standard   string    // Strength Level name of the standard
	E1RM       float64   // best estimated 1RM in the window
	HighReps   bool      // estimated from sets above progressMaxReps only: less reliable
	Ignored    bool      // a rough estimate left out of this group's level, which has better ones
	Note       string    // how the load was derived (per dumbbell, assisted, bodyweight), empty for the logged weight
	Level      float64   // 0..5
	Thresholds []float64 // kg for Beginner..Elite at your bodyweight
	Expected   float64   // kg at your overall level
	Groups     []string
}

// FocusGroup is a muscle group with its level, lag and volume.
type FocusGroup struct {
	Name        string
	Level       float64 // median level of its lifts; meaningful only with Lifts
	HasLevel    bool
	Lag         float64 // overall level − group level, positive when behind
	SetsPerWeek float64
	Status      string // focus | watch | balanced | ahead | unscored
	Advice      string
	Lifts       []FocusLift
}

type FocusReport struct {
	Sex          string
	BodyweightKg float64
	Overall      float64
	Groups       []FocusGroup // focus first, by lag; then watch, balanced, ahead, unscored
	Unmapped     []string     // exercises trained in the window without a standard
	Problem      string       // set when there is nothing to show, with what is missing
}

// LevelName names the level a score is at ("Novice" for 2.0–2.99).
func LevelName(level float64) string {
	i := int(math.Floor(level))
	if i < 0 {
		i = 0
	}
	if i >= len(focusLevelNames) {
		i = len(focusLevelNames) - 1
	}
	return focusLevelNames[i]
}

// weighInsBefore keeps the weigh-ins before end.
func weighInsBefore(body []BodyMeasurement, end time.Time) []BodyMeasurement {
	out := make([]BodyMeasurement, 0, len(body))
	for _, b := range body {
		if b.MeasuredAt.Before(end) {
			out = append(out, b)
		}
	}
	return out
}

// focusBodyweight is the median weigh-in over focusWeightDays days up to the latest one.
func focusBodyweight(body []BodyMeasurement) float64 {
	var latest time.Time
	for _, b := range body {
		if b.Weight > 0 && b.MeasuredAt.After(latest) {
			latest = b.MeasuredAt
		}
	}
	if latest.IsZero() {
		return 0
	}
	from := latest.AddDate(0, 0, -focusWeightDays)
	var w []float64
	for _, b := range body {
		if b.Weight > 0 && !b.MeasuredAt.Before(from) && !b.MeasuredAt.After(latest) {
			w = append(w, b.Weight)
		}
	}
	return medianOf(w)
}

// thresholdsAt interpolates a standard's table (rows of bodyweight and the five levels) linearly
// at bw, clamped to the table's range.
func thresholdsAt(rows [][6]float64, bw float64) []float64 {
	if len(rows) == 0 {
		return nil
	}
	at := func(r [6]float64) []float64 { return []float64{r[1], r[2], r[3], r[4], r[5]} }
	if bw <= rows[0][0] {
		return at(rows[0])
	}
	for i := 1; i < len(rows); i++ {
		if bw <= rows[i][0] {
			a, b := rows[i-1], rows[i]
			f := (bw - a[0]) / (b[0] - a[0])
			out := make([]float64, 5)
			for j := range out {
				out[j] = a[j+1] + f*(b[j+1]-a[j+1])
			}
			return out
		}
	}
	return at(rows[len(rows)-1])
}

// levelOf places an e1RM on the five thresholds: 1 at Beginner, 5 at Elite, linear in between,
// e1RM/Beginner below it, and up to 5.5 above Elite at the Advanced→Elite step.
func levelOf(e1rm float64, th []float64) float64 {
	if len(th) != 5 || e1rm <= 0 {
		return 0
	}
	if e1rm < th[0] {
		return e1rm / th[0]
	}
	for i := 1; i < 5; i++ {
		if e1rm < th[i] {
			return float64(i) + (e1rm-th[i-1])/(th[i]-th[i-1])
		}
	}
	return math.Min(5.5, 5+(e1rm-th[4])/(th[4]-th[3]))
}

// weightAtLevel is the inverse of levelOf: the kg a level stands for on these thresholds.
func weightAtLevel(level float64, th []float64) float64 {
	if len(th) != 5 {
		return 0
	}
	switch {
	case level <= 1:
		return level * th[0]
	case level >= 5:
		return th[4] + (level-5)*(th[4]-th[3])
	}
	i := int(math.Floor(level))
	return th[i-1] + (level-float64(i))*(th[i]-th[i-1])
}

// loadFor is the load a set is compared with: half the logged total for two-dumbbell exercises (the
// standards count one dumbbell); the whole body for bodyweight standards (dips, pull-ups), i.e. bodyweight
// plus the added weight, or for assisted sets the working load entries already carry (applyLoads).
func loadFor(e WorkoutLogEntry, std strengthStandard, assisted map[int]bool, bodyweight float64) float64 {
	switch {
	case focusTwoDumbbells[e.ExerciseID]:
		return e.Weight / 2
	case std.Reps && (assisted[e.ExerciseID] || e.Bodyweight):
		return e.Weight // applyLoads already turned it into the whole load
	case std.Reps:
		return bodyweight + e.Weight
	}
	return e.Weight
}

// repsThresholds turns a bodyweight standard's max reps per level into the load lifted once (Epley):
// bodyweight × (1 + (reps − 1) / 30). This matches the 1RMs Strength Level states for these exercises
// (dips, Intermediate: 20 reps ≈ +49 kg at about 80 kg). Zero reps ("< 1") gives just under bodyweight.
func repsThresholds(reps []float64, bodyweight float64) []float64 {
	out := make([]float64, len(reps))
	for i, r := range reps {
		out[i] = bodyweight * (1 + (r-1)/30)
	}
	return out
}

// liftNote explains how a lift's load was derived, empty when it is the logged weight.
func liftNote(id int, std strengthStandard, assisted map[int]bool) string {
	switch {
	case focusTwoDumbbells[id]:
		return "per dumbbell: the logged total ÷ 2"
	case std.Reps && assisted[id]:
		return "assisted: bodyweight that day − machine assistance"
	case std.Reps:
		return "bodyweight + added weight"
	}
	return ""
}

func computeFocus(now time.Time, sex string, body []BodyMeasurement, entries []WorkoutLogEntry,
	exercises []WorkoutExercise, assisted map[int]bool) FocusReport {
	r := FocusReport{Sex: sex}
	if sex != "male" && sex != "female" {
		r.Problem = "The strength standards differ by sex. Set it on the settings page."
		return r
	}
	// Everything as of the end of now's day: later sets and weigh-ins don't count, so the timeline
	// can evaluate past dates
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	asOf := today.Format("2006-01-02")
	r.BodyweightKg = focusBodyweight(weighInsBefore(body, today.AddDate(0, 0, 1)))
	if r.BodyweightKg == 0 {
		r.Problem = "No weigh-in yet: the standards depend on bodyweight."
		return r
	}

	exByID := map[int]WorkoutExercise{}
	for _, e := range exercises {
		exByID[e.ID] = e
	}
	strengthFrom := today.AddDate(0, 0, -7*focusStrengthWeeks).Format("2006-01-02")
	volumeFrom := today.AddDate(0, 0, -7*focusVolumeWeeks).Format("2006-01-02")

	best := map[int]float64{}     // sets of up to progressMaxReps reps
	bestHigh := map[int]float64{} // sets up to focusHighRepMax reps
	sets := map[string]int{}
	for _, e := range entries {
		if e.Date < strengthFrom || e.Date > asOf {
			continue
		}
		ex := exByID[e.ExerciseID]
		if e.Date >= volumeFrom && e.Repetitions > 0 {
			for _, g := range muscleGroups(ex) {
				sets[g]++
			}
		}
		if e.Timed {
			continue // a hold: no 1RM to compare with a standard
		}
		std := strengthStandards[focusExerciseStandards[e.ExerciseID]]
		load := loadFor(e, std, assisted, r.BodyweightKg)
		if load <= 0 || e.Repetitions <= 0 || e.Repetitions > focusHighRepMax {
			continue
		}
		v := load * (1 + float64(e.Repetitions-1)/30) // Epley, as progressE1RM
		if e.Repetitions <= progressMaxReps {
			best[e.ExerciseID] = math.Max(best[e.ExerciseID], v)
		} else {
			bestHigh[e.ExerciseID] = math.Max(bestHigh[e.ExerciseID], v)
		}
	}

	groups := map[string]*FocusGroup{}
	group := func(name string) *FocusGroup {
		if groups[name] == nil {
			groups[name] = &FocusGroup{Name: name}
		}
		return groups[name]
	}
	for g, n := range sets {
		group(g).SetsPerWeek = float64(n) / focusVolumeWeeks
	}

	trained := map[int]bool{}
	for id := range best {
		trained[id] = true
	}
	for id := range bestHigh {
		trained[id] = true
	}
	ids := make([]int, 0, len(trained))
	for id := range trained {
		ids = append(ids, id)
	}
	sort.Ints(ids)
	var lifts []*FocusLift
	for _, id := range ids {
		ex := exByID[id]
		slug := focusExerciseStandards[id]
		std, ok := strengthStandards[slug]
		gs := focusStandardGroups[slug]
		if !ok || len(gs) == 0 {
			if len(muscleGroups(ex)) > 0 {
				r.Unmapped = append(r.Unmapped, exerciseLabel(ex, id))
			}
			continue
		}
		rows := std.Male
		if sex == "female" {
			rows = std.Female
		}
		th := thresholdsAt(rows, r.BodyweightKg)
		if std.Reps {
			th = repsThresholds(th, r.BodyweightKg)
		}
		e1rm, high := best[id], false
		if e1rm == 0 {
			e1rm, high = bestHigh[id], true
		}
		l := &FocusLift{ExerciseID: id, Name: exerciseLabel(ex, id), Standard: std.Name, E1RM: math.Round(e1rm*10) / 10,
			HighReps: high, Level: levelOf(e1rm, th), Thresholds: th, Groups: gs, Note: liftNote(id, std, assisted)}
		lifts = append(lifts, l)
	}

	// Group levels from the lifts, the overall level from the groups
	// Estimates from sets above progressMaxReps only are rough (1RM predictions get less accurate as
	// the reps rise, Reynolds et al. 2006, ref. 42): they count only for groups without better ones.
	precise := map[string][]float64{}
	rough := map[string][]float64{}
	for _, l := range lifts {
		for _, g := range l.Groups {
			if l.HighReps {
				rough[g] = append(rough[g], l.Level)
			} else {
				precise[g] = append(precise[g], l.Level)
			}
		}
	}
	var levels []float64
	for _, g := range sortedKeys(precise, rough) {
		ls := precise[g]
		if len(ls) == 0 {
			ls = rough[g]
		}
		fg := group(g)
		fg.Level, fg.HasLevel = medianOf(ls), true
		levels = append(levels, fg.Level)
	}
	if len(levels) < focusMinGroups {
		r.Problem = "Too few muscle groups with a strength standard in the last 8 weeks to compare them."
		return r
	}
	r.Overall = medianOf(levels)

	for _, l := range lifts {
		for i := range l.Thresholds {
			l.Thresholds[i] = math.Round(l.Thresholds[i])
		}
		l.Expected = math.Round(weightAtLevel(r.Overall, l.Thresholds)*2) / 2
		for _, g := range l.Groups {
			lift := *l
			lift.Ignored = l.HighReps && len(precise[g]) > 0
			groups[g].Lifts = append(groups[g].Lifts, lift)
		}
	}

	for _, g := range groups {
		classifyFocus(g, r.Overall)
		sort.Slice(g.Lifts, func(i, j int) bool { return g.Lifts[i].Level < g.Lifts[j].Level })
		r.Groups = append(r.Groups, *g)
	}
	rank := map[string]int{"focus": 0, "watch": 1, "balanced": 2, "ahead": 3, "unscored": 4}
	sort.Slice(r.Groups, func(i, j int) bool {
		a, b := r.Groups[i], r.Groups[j]
		if rank[a.Status] != rank[b.Status] {
			return rank[a.Status] < rank[b.Status]
		}
		if a.HasLevel && a.Lag != b.Lag {
			return a.Lag > b.Lag
		}
		if a.SetsPerWeek != b.SetsPerWeek {
			return a.SetsPerWeek < b.SetsPerWeek
		}
		return a.Name < b.Name
	})
	return r
}

func classifyFocus(g *FocusGroup, overall float64) {
	lowVolume := g.SetsPerWeek < focusMinSets
	if !g.HasLevel {
		g.Status = "unscored"
		if lowVolume {
			g.Advice = "No strength standard for its exercises; below 10 sets a week."
		} else {
			g.Advice = "No strength standard for its exercises."
		}
		return
	}
	g.Lag = math.Round((overall-g.Level)*100) / 100
	switch {
	case g.Lag >= focusFocusLevels:
		g.Status = "focus"
	case g.Lag >= focusWatchLevels:
		g.Status = "watch"
	case g.Lag <= -focusFocusLevels:
		g.Status = "ahead"
	default:
		g.Status = "balanced"
	}
	switch g.Status {
	case "focus", "watch":
		if lowVolume {
			g.Advice = "Raise it to 10+ hard sets a week, then keep adding load or reps."
		} else {
			g.Advice = "It already gets 10+ sets a week: train it first in the session and push the progression."
		}
	case "ahead":
		g.Advice = "Ahead of the rest. Maintenance volume is enough while others catch up."
	default:
		if lowVolume {
			g.Advice = "In line with the rest, on less than 10 sets a week."
		} else {
			g.Advice = "In line with the rest."
		}
	}
}

func exerciseLabel(ex WorkoutExercise, id int) string {
	if ex.Name != "" {
		return ex.Name
	}
	return "Exercise " + strconv.Itoa(id)
}

// FocusSnapshot is the focus report as of one date, for the timeline: what the page shows without the
// lift tables.
type FocusSnapshot struct {
	Date        string               `json:"date"`
	Overall     float64              `json:"overall"`
	OverallName string               `json:"overallName"`
	Bodyweight  float64              `json:"bodyweight"`
	Problem     string               `json:"problem,omitempty"`
	Groups      []FocusSnapshotGroup `json:"groups"`
}

type FocusSnapshotGroup struct {
	Name        string  `json:"name"`
	Status      string  `json:"status"`
	Tone        string  `json:"tone"`
	HasLevel    bool    `json:"hasLevel"`
	Level       float64 `json:"level"`
	LevelName   string  `json:"levelName"`
	Lag         float64 `json:"lag"`
	SetsPerWeek float64 `json:"setsPerWeek"`
	Advice      string  `json:"advice"`
}

func snapshotOf(date string, r FocusReport) FocusSnapshot {
	s := FocusSnapshot{Date: date, Overall: round2(r.Overall), OverallName: LevelName(r.Overall),
		Bodyweight: round2(r.BodyweightKg), Problem: r.Problem, Groups: []FocusSnapshotGroup{}}
	for _, g := range r.Groups {
		s.Groups = append(s.Groups, FocusSnapshotGroup{Name: g.Name, Status: g.Status, Tone: focusTones[g.Status],
			HasLevel: g.HasLevel, Level: round2(g.Level), LevelName: LevelName(g.Level), Lag: g.Lag,
			SetsPerWeek: round2(g.SetsPerWeek), Advice: g.Advice})
	}
	return s
}

// focusTimeline evaluates the focus report at the end of every week (Sunday) from the week of the
// first logged set, and today as the last point, oldest first.
func focusTimeline(now time.Time, sex string, body []BodyMeasurement, entries []WorkoutLogEntry,
	exercises []WorkoutExercise, assisted map[int]bool) []FocusSnapshot {
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	first := ""
	for _, e := range entries {
		if e.Repetitions > 0 && (first == "" || e.Date < first) {
			first = e.Date
		}
	}
	var out []FocusSnapshot
	if start, err := time.Parse("2006-01-02", first); err == nil {
		sunday := start.AddDate(0, 0, (7-int(start.Weekday()))%7)
		for d := sunday; d.Before(today); d = d.AddDate(0, 0, 7) {
			out = append(out, snapshotOf(d.Format("2006-01-02"), computeFocus(d, sex, body, entries, exercises, assisted)))
		}
	}
	return append(out, snapshotOf(today.Format("2006-01-02"), computeFocus(now, sex, body, entries, exercises, assisted)))
}

// sortedKeys returns the keys of both maps, sorted, so results don't depend on map order.
func sortedKeys(a, b map[string][]float64) []string {
	seen := map[string]bool{}
	var out []string
	for _, m := range []map[string][]float64{a, b} {
		for k := range m {
			if !seen[k] {
				seen[k] = true
				out = append(out, k)
			}
		}
	}
	sort.Strings(out)
	return out
}
