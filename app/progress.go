package main

import (
	"math"
	"sort"
	"time"
)

// Weight vs. training on the body page, one point per calendar week (Monday, UTC).
//
// Total volume load (kg × reps) is not shown as the headline because it is a poor proxy for muscle growth.
// It rises when you add sets or switch to higher reps, and lighter loads build similar muscle with very
// different volume load. Hard sets per muscle are the volume measure the hypertrophy dose-response
// research uses. Load at a fixed rep range (estimated 1RM) is the usual practical proxy for whether
// muscle is kept or gained. A deficit blunts lean-mass gains but not strength gains, so strength
// holding or rising while weight drops means fat loss with muscle kept, not proof of growth.

const (
	progressMaxReps     = 12 // e1RM from sets above this is too unreliable (same as recommend.StrengthMaxReps)
	progressMinSessions = 3  // an exercise counts towards the strength index once logged on this many weeks
	progressTrendWeeks  = 8  // window of the verdict
	progressFlatStrPct  = 0.5
	progressFlatWtPct   = 0.1
)

type ProgressWeek struct {
	Week       string   `json:"week"` // Monday, YYYY-MM-DD
	WeightKg   *float64 `json:"weight"`
	Sets       int      `json:"sets"`
	VolumeLoad float64  `json:"volume_load"`
	Strength   *float64 `json:"strength"`          // median per-exercise e1RM, % of that exercise's own median
	RelStr     *float64 `json:"relative_strength"` // strength per kg bodyweight, % of the median ratio
}

type ProgressVerdict struct {
	Weeks         int     `json:"weeks"`
	WeightPctWeek float64 `json:"weight_pct_week"`
	StrengthPctWk float64 `json:"strength_pct_week"`
	SetsPerWeek   float64 `json:"sets_per_week"`
	Valid         bool    `json:"valid"`
	Headline      string  `json:"headline"`
	Detail        string  `json:"detail"`
	Tone          string  `json:"tone"` // Bootstrap colour
}

func mondayKey(t time.Time) string {
	t = time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
	return t.AddDate(0, 0, -((int(t.Weekday()) + 6) % 7)).Format("2006-01-02")
}

func progressE1RM(weight float64, reps int) float64 {
	if reps <= 0 || weight <= 0 || reps > progressMaxReps {
		return 0
	}
	return weight * (1 + float64(reps-1)/30) // Epley, exact at one rep
}

func medianOf(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	s := append([]float64(nil), v...)
	sort.Float64s(s)
	if n := len(s); n%2 == 1 {
		return s[n/2]
	} else {
		return (s[n/2-1] + s[n/2]) / 2
	}
}

func buildProgress(body []BodyMeasurement, entries []WorkoutLogEntry, exercises []WorkoutExercise) []ProgressWeek {
	exByID := make(map[int]WorkoutExercise, len(exercises))
	for _, e := range exercises {
		exByID[e.ID] = e
	}

	weights := map[string][]float64{}
	for _, b := range body {
		if b.Weight > 0 {
			k := mondayKey(b.MeasuredAt)
			weights[k] = append(weights[k], b.Weight)
		}
	}

	sets := map[string]int{}
	load := map[string]float64{}
	top := map[int]map[string]float64{} // exercise -> week -> best e1RM
	for _, e := range entries {
		t, err := time.Parse("2006-01-02", e.Date)
		if err != nil || e.Repetitions <= 0 {
			continue
		}
		k := mondayKey(t)
		ex, known := exByID[e.ExerciseID]
		if known && len(muscleGroups(ex)) == 0 {
			continue // cardio and whole-body machines: not resistance volume
		}
		sets[k]++
		if e.Timed {
			continue // a hold: a set, but seconds aren't repetitions for volume load or e1RM
		}
		load[k] += e.Weight * float64(e.Repetitions)
		if v := progressE1RM(e.Weight, e.Repetitions); v > 0 {
			if top[e.ExerciseID] == nil {
				top[e.ExerciseID] = map[string]float64{}
			}
			top[e.ExerciseID][k] = math.Max(top[e.ExerciseID][k], v)
		}
	}

	ratios := map[string][]float64{}
	for _, byWeek := range top {
		if len(byWeek) < progressMinSessions {
			continue
		}
		var vals []float64
		for _, v := range byWeek {
			vals = append(vals, v)
		}
		med := medianOf(vals)
		for k, v := range byWeek {
			ratios[k] = append(ratios[k], v/med)
		}
	}

	var keys []string
	for _, m := range []map[string][]float64{weights, ratios} {
		for k := range m {
			keys = append(keys, k)
		}
	}
	for k := range sets {
		keys = append(keys, k)
	}
	if len(keys) == 0 {
		return nil
	}
	sort.Strings(keys)
	first, _ := time.Parse("2006-01-02", keys[0])
	last, _ := time.Parse("2006-01-02", keys[len(keys)-1])

	var out []ProgressWeek
	for t := first; !t.After(last); t = t.AddDate(0, 0, 7) {
		k := t.Format("2006-01-02")
		w := ProgressWeek{Week: k, Sets: sets[k], VolumeLoad: math.Round(load[k])}
		if v := weights[k]; len(v) > 0 {
			m := round2(medianOf(v))
			w.WeightKg = &m
		}
		if r := ratios[k]; len(r) > 0 {
			s := round2(medianOf(r) * 100)
			w.Strength = &s
		}
		out = append(out, w)
	}

	// Relative strength: strength per kg, as % of its own median, so it reads like the strength line.
	var rel []float64
	for _, w := range out {
		if w.Strength != nil && w.WeightKg != nil {
			rel = append(rel, *w.Strength / *w.WeightKg)
		}
	}
	if med := medianOf(rel); med > 0 {
		for i := range out {
			if out[i].Strength != nil && out[i].WeightKg != nil {
				r := round2(*out[i].Strength / *out[i].WeightKg / med * 100)
				out[i].RelStr = &r
			}
		}
	}
	return out
}

// slopePct is the least-squares slope of the non-nil values, in % of their mean per week.
func slopePct(vals []*float64) (float64, bool) {
	var x, y []float64
	for i, v := range vals {
		if v != nil {
			x = append(x, float64(i))
			y = append(y, *v)
		}
	}
	if len(x) < 3 {
		return 0, false
	}
	var mx, my float64
	for i := range x {
		mx += x[i]
		my += y[i]
	}
	mx /= float64(len(x))
	my /= float64(len(y))
	var num, den float64
	for i := range x {
		num += (x[i] - mx) * (y[i] - my)
		den += (x[i] - mx) * (x[i] - mx)
	}
	if den == 0 || my == 0 {
		return 0, false
	}
	return num / den / my * 100, true
}

// progressVerdict reads the last progressTrendWeeks weeks (ending with the newest week).
func progressVerdict(weeks []ProgressWeek) ProgressVerdict {
	n := len(weeks)
	if n > progressTrendWeeks {
		weeks = weeks[n-progressTrendWeeks:]
	}
	v := ProgressVerdict{Weeks: len(weeks), Tone: "secondary"}
	var wt, st []*float64
	var sets int
	for _, w := range weeks {
		wt = append(wt, w.WeightKg)
		st = append(st, w.Strength)
		sets += w.Sets
	}
	if len(weeks) > 0 {
		v.SetsPerWeek = float64(sets) / float64(len(weeks))
	}
	ws, okW := slopePct(wt)
	ss, okS := slopePct(st)
	if !okW || !okS {
		v.Headline = "Not enough data yet"
		v.Detail = "Needs at least 3 weeks with weigh-ins and 3 with strength sets (exercises logged in 3+ weeks, ≤ 12 reps) in the last 8 weeks."
		return v
	}
	v.Valid = true
	v.WeightPctWeek = round2(ws)
	v.StrengthPctWk = round2(ss)
	wDir := trendDir(ws, progressFlatWtPct)
	sDir := trendDir(ss, progressFlatStrPct)
	switch {
	case wDir < 0 && sDir >= 0:
		v.Tone = "success"
		v.Headline = "Losing weight, strength kept"
		if sDir > 0 {
			v.Headline = "Losing weight, getting stronger"
		}
		v.Detail = "Fat loss with muscle most likely kept. Strength can rise in a deficit even when muscle doesn't, so this alone doesn't prove growth. Check the waist trend too."
	case wDir < 0 && sDir < 0:
		v.Tone = "danger"
		v.Headline = "Losing weight and strength"
		v.Detail = "Could be lost muscle, too large a deficit or poor recovery. Check protein, the rate of loss and fatigue."
	case wDir > 0 && sDir > 0:
		v.Tone = "info"
		v.Headline = "Gaining weight, getting stronger"
		v.Detail = "What a lean bulk should look like. The waist trend tells how much of the gain is fat."
	case wDir > 0:
		v.Tone = "warning"
		v.Headline = "Gaining weight without getting stronger"
		v.Detail = "Gaining with no strength gain is probably mostly fat. Check effort and sets per muscle."
	case sDir > 0:
		v.Tone = "success"
		v.Headline = "Stable weight, getting stronger"
		v.Detail = "Maintenance or slow recomposition. Expected for a trained lifter at maintenance."
	case sDir < 0:
		v.Tone = "warning"
		v.Headline = "Stable weight, strength dropping"
		v.Detail = "Look at recovery, sleep and whether hard sets dropped."
	default:
		v.Headline = "Weight and strength both stable"
		v.Detail = "Maintaining. To grow, add hard sets or a small surplus."
	}
	return v
}

func trendDir(pct, flat float64) int {
	switch {
	case pct > flat:
		return 1
	case pct < -flat:
		return -1
	}
	return 0
}
