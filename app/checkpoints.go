package main

import (
	"fmt"
	"math"
	"sort"
	"time"
)

// Checkpoints: frozen 4-week snapshots of weight, training and nutrition. A checkpoint is taken
//
//   - "first":   at the first week with a full window of data,
//   - "revisit": when the weight comes back to the level of an older checkpoint (±0.5 kg, 8+ weeks
//     older) after having been away from it,
//   - "weight":  when the weight moved 2+ kg since the last checkpoint,
//   - "period":  6 weeks after the last checkpoint otherwise,
//
// with at least 3 weeks between two checkpoints. Each one is compared with the newest earlier
// checkpoint at about the same weight (±1 kg, windows not overlapping): at the same bodyweight,
// more strength and more volume per kg bodyweight mean real progress, independent of the diet phase.
// Without one it is compared with the previous checkpoint.
//
// Strength is compared per exercise (best estimated 1RM in each window, exercises in both windows),
// not with the body page's strength index, whose baseline moves as new data comes in.

const (
	cpVersion       = "1"
	cpWindowWeeks   = 4
	cpMinGapWeeks   = 3
	cpPeriodWeeks   = 6
	cpWeightStepKg  = 2.0
	cpRevisitKg     = 0.5 // trigger: back within this of an older checkpoint
	cpRevisitAfter  = 8   // weeks the older checkpoint must lie back
	cpSimilarKg     = 1.0 // comparison: "around the same weight"
	cpStrengthPct   = 2.0
	cpVolumePct     = 5.0
	cpSetsPct       = 10.0
	cpSessionsDelta = 0.5
	cpProteinDelta  = 0.1 // g/kg
	cpProteinMin    = 1.6 // g/kg, lower end of the range for lifters (Morton et al. 2018)
	cpBodyFatDelta  = 0.5 // percentage points
)

var cpReasonLabels = map[string]string{
	"first":   "First checkpoint",
	"revisit": "Back at an earlier weight",
	"weight":  "Weight moved 2+ kg",
	"period":  "6 weeks since the last one",
}

type CheckpointLift struct {
	ExerciseID int     `json:"id"`
	Name       string  `json:"name"`
	E1RM       float64 `json:"e1rm"`
}

// CheckpointSnapshot covers the cpWindowWeeks weeks ending with Week (all values per week).
type CheckpointSnapshot struct {
	Week          string             `json:"week"` // Monday of the last week of the window
	From          string             `json:"from"` // Monday of the first week
	Reason        string             `json:"reason"`
	WeightKg      float64            `json:"weight"` // median weigh-in of the checkpoint week
	BodyFat       *float64           `json:"body_fat,omitempty"`
	Weeks         int                `json:"weeks"`
	Sessions      float64            `json:"sessions_per_week"`
	Sets          float64            `json:"sets_per_week"`
	Volume        float64            `json:"volume_per_week"` // kg × reps
	Lifts         []CheckpointLift   `json:"lifts"`
	MuscleSets    map[string]float64 `json:"muscle_sets"`
	Kcal          *float64           `json:"kcal,omitempty"`
	ProteinG      *float64           `json:"protein_g,omitempty"`
	NutritionDays int                `json:"nutrition_days"`
}

func (s CheckpointSnapshot) VolumePerKg() float64 {
	if s.WeightKg <= 0 {
		return 0
	}
	return s.Volume / s.WeightKg
}

func (s CheckpointSnapshot) ProteinPerKg() *float64 {
	if s.ProteinG == nil || s.WeightKg <= 0 {
		return nil
	}
	v := *s.ProteinG / s.WeightKg
	return &v
}

// Checkpoint mirrors a stored row of the API.
type Checkpoint struct {
	Week      string             `json:"week"`
	Reason    string             `json:"reason"`
	Version   string             `json:"version"`
	CreatedAt time.Time          `json:"created_at"`
	Snapshot  CheckpointSnapshot `json:"snapshot"`
}

func (c Checkpoint) ReasonLabel() string { return cpReasonLabels[c.Reason] }

func (c Checkpoint) Date() string {
	t, err := time.Parse("2006-01-02", c.Week)
	if err != nil {
		return c.Week
	}
	return t.Format("2 Jan 2006")
}

type cpMark struct {
	idx    int
	reason string
}

// detectCheckpoints picks checkpoint weeks from the weekly series. Weeks from current on (the
// running week) are left out so a half week is never frozen.
func detectCheckpoints(weeks []ProgressWeek, current string) []cpMark {
	var out []cpMark
	for i, w := range weeks {
		if w.Week >= current {
			break
		}
		if w.WeightKg == nil || i < cpWindowWeeks-1 {
			continue
		}
		sets := 0
		for _, x := range weeks[i-cpWindowWeeks+1 : i+1] {
			sets += x.Sets
		}
		if sets == 0 {
			continue
		}
		wt := *w.WeightKg
		if len(out) == 0 {
			out = append(out, cpMark{i, "first"})
			continue
		}
		last := out[len(out)-1]
		since := i - last.idx
		if since < cpMinGapWeeks {
			continue
		}
		lastWt := *weeks[last.idx].WeightKg
		reason := ""
		if math.Abs(wt-lastWt) > cpRevisitKg {
			for _, m := range out[:len(out)-1] {
				if i-m.idx >= cpRevisitAfter && math.Abs(*weeks[m.idx].WeightKg-wt) <= cpRevisitKg {
					reason = "revisit"
					break
				}
			}
		}
		if reason == "" && math.Abs(wt-lastWt) >= cpWeightStepKg {
			reason = "weight"
		}
		if reason == "" && since >= cpPeriodWeeks {
			reason = "period"
		}
		if reason != "" {
			out = append(out, cpMark{i, reason})
		}
	}
	return out
}

// buildSnapshot computes the snapshot of the window ending with weeks[m.idx].
func buildSnapshot(m cpMark, weeks []ProgressWeek, body []BodyMeasurement, entries []WorkoutLogEntry,
	exercises []WorkoutExercise, nutrition []NutritionLog) CheckpointSnapshot {
	end := weeks[m.idx].Week
	endT, _ := time.Parse("2006-01-02", end)
	fromT := endT.AddDate(0, 0, -7*(cpWindowWeeks-1))
	untilT := endT.AddDate(0, 0, 7) // exclusive
	from, until := fromT.Format("2006-01-02"), untilT.Format("2006-01-02")
	n := float64(cpWindowWeeks)

	s := CheckpointSnapshot{Week: end, From: from, Reason: m.reason, WeightKg: *weeks[m.idx].WeightKg,
		Weeks: cpWindowWeeks, MuscleSets: map[string]float64{}}

	exByID := make(map[int]WorkoutExercise, len(exercises))
	for _, e := range exercises {
		exByID[e.ID] = e
	}
	days := map[string]bool{}
	best := map[int]float64{}
	var sets int
	var volume float64
	for _, e := range entries {
		if e.Date < from || e.Date >= until || e.Repetitions <= 0 {
			continue
		}
		ex, known := exByID[e.ExerciseID]
		groups := muscleGroups(ex)
		if known && len(groups) == 0 {
			continue // cardio and whole-body machines
		}
		days[e.Date] = true
		sets++
		for _, g := range groups {
			s.MuscleSets[g]++
		}
		if e.Timed {
			continue // a hold: a set, but seconds aren't repetitions for volume load or e1RM
		}
		volume += e.Weight * float64(e.Repetitions)
		if v := progressE1RM(e.Weight, e.Repetitions); v > best[e.ExerciseID] {
			best[e.ExerciseID] = v
		}
	}
	s.Sessions = round2(float64(len(days)) / n)
	s.Sets = round2(float64(sets) / n)
	s.Volume = math.Round(volume / n)
	for g, v := range s.MuscleSets {
		s.MuscleSets[g] = round2(v / n)
	}
	for id, v := range best {
		name := exByID[id].Name
		if name == "" {
			name = fmt.Sprintf("Exercise %d", id)
		}
		s.Lifts = append(s.Lifts, CheckpointLift{ExerciseID: id, Name: name, E1RM: round2(v)})
	}
	sort.Slice(s.Lifts, func(i, j int) bool { return s.Lifts[i].ExerciseID < s.Lifts[j].ExerciseID })

	// Body fat: median of the last two weeks of the window (BIA is noisy day to day).
	bfFrom := endT.AddDate(0, 0, -7).Format("2006-01-02")
	var bf []float64
	for _, b := range body {
		if d := b.MeasuredAt.UTC().Format("2006-01-02"); b.BodyFat > 0 && d >= bfFrom && d < until {
			bf = append(bf, b.BodyFat)
		}
	}
	if len(bf) > 0 {
		v := round2(medianOf(bf))
		s.BodyFat = &v
	}

	var kcal, prot float64
	for _, d := range nutrition {
		if d.Date >= from && d.Date < until && d.Calories > 0 {
			s.NutritionDays++
			kcal += d.Calories
			prot += d.Protein
		}
	}
	if s.NutritionDays >= 7 { // fewer logged days say little about the window
		k := math.Round(kcal / float64(s.NutritionDays))
		p := round2(prot / float64(s.NutritionDays))
		s.Kcal, s.ProteinG = &k, &p
	}
	return s
}

// computeCheckpoints returns all checkpoints the data yields, oldest first.
func computeCheckpoints(now time.Time, body []BodyMeasurement, entries []WorkoutLogEntry,
	exercises []WorkoutExercise, nutrition []NutritionLog) []Checkpoint {
	weeks := buildProgress(body, entries, exercises)
	var out []Checkpoint
	for _, m := range detectCheckpoints(weeks, mondayKey(now)) {
		s := buildSnapshot(m, weeks, body, entries, exercises, nutrition)
		out = append(out, Checkpoint{Week: s.Week, Reason: m.reason, Version: cpVersion, Snapshot: s})
	}
	return out
}

// --- Comparison ---

type CPIndicator struct {
	Label string
	Then  string
	Now   string
	Delta string
	Tone  string // success | danger | secondary
	Note  string // what to keep doing / what to look at
}

type LiftChange struct {
	Name string
	Then float64
	Now  float64
	Pct  float64
}

type CPComparison struct {
	Ref         *Checkpoint
	SameWeight  bool
	WeightDelta float64
	Headline    string
	Tone        string
	Indicators  []CPIndicator
	Keep        []string
	Watch       []string
	SharedLifts int
	Gainers     []LiftChange
	Losers      []LiftChange
	Muscles     []MuscleChange
}

type MuscleChange struct {
	Group string
	Then  float64
	Now   float64
	Tone  string
}

// sameWeightRefs are the earlier checkpoints at about the same weight whose windows don't overlap
// cur's, newest first.
func sameWeightRefs(all []Checkpoint, cur Checkpoint) []Checkpoint {
	curT, _ := time.Parse("2006-01-02", cur.Week)
	limit := curT.AddDate(0, 0, -7*cpWindowWeeks).Format("2006-01-02")
	var out []Checkpoint
	for i := len(all) - 1; i >= 0; i-- {
		c := all[i]
		if c.Week <= limit && math.Abs(c.Snapshot.WeightKg-cur.Snapshot.WeightKg) <= cpSimilarKg {
			out = append(out, c)
		}
	}
	return out
}

// defaultRef is the newest same-weight checkpoint, else the previous checkpoint.
func defaultRef(all []Checkpoint, cur Checkpoint) *Checkpoint {
	if refs := sameWeightRefs(all, cur); len(refs) > 0 {
		return &refs[0]
	}
	for i := len(all) - 1; i >= 0; i-- {
		if all[i].Week < cur.Week {
			return &all[i]
		}
	}
	return nil
}

func pctChange(then, now float64) float64 {
	if then == 0 {
		return 0
	}
	return (now/then - 1) * 100
}

func toneOf(delta, threshold float64) string {
	switch {
	case delta >= threshold:
		return "success"
	case delta <= -threshold:
		return "danger"
	}
	return "secondary"
}

func compareCheckpoints(cur Checkpoint, ref *Checkpoint) CPComparison {
	c := CPComparison{Ref: ref, Tone: "secondary"}
	if ref == nil {
		c.Headline = "Nothing to compare with yet"
		return c
	}
	a, b := ref.Snapshot, cur.Snapshot
	c.WeightDelta = round2(b.WeightKg - a.WeightKg)
	c.SameWeight = math.Abs(c.WeightDelta) <= cpSimilarKg
	add := func(ind CPIndicator, keep, watch string) {
		c.Indicators = append(c.Indicators, ind)
		switch ind.Tone {
		case "success":
			if keep != "" {
				c.Keep = append(c.Keep, keep)
			}
		case "danger":
			if watch != "" {
				c.Watch = append(c.Watch, watch)
			}
		}
	}

	// Strength: median per-exercise change of the best e1RM, over exercises in both windows.
	then := map[int]CheckpointLift{}
	for _, l := range a.Lifts {
		then[l.ExerciseID] = l
	}
	var changes []float64
	var lifts []LiftChange
	for _, l := range b.Lifts {
		if p, ok := then[l.ExerciseID]; ok && p.E1RM > 0 {
			ch := pctChange(p.E1RM, l.E1RM)
			changes = append(changes, ch)
			lifts = append(lifts, LiftChange{Name: l.Name, Then: p.E1RM, Now: l.E1RM, Pct: round2(ch)})
		}
	}
	c.SharedLifts = len(changes)
	strength := 0.0
	hasStrength := len(changes) >= 2
	if hasStrength {
		strength = medianOf(changes)
		add(CPIndicator{Label: "Strength (est. 1RM)", Then: "100 %", Now: fmt.Sprintf("%.0f %%", 100+strength),
			Delta: fmt.Sprintf("%+.1f %%", strength), Tone: toneOf(strength, cpStrengthPct),
			Note: fmt.Sprintf("median over %d exercises done in both windows", len(changes))},
			"Keep the progression: you lift more than back then",
			"You lift less than back then: check recovery, protein and effort")
		rel := ((1+strength/100)*a.WeightKg/b.WeightKg - 1) * 100
		add(CPIndicator{Label: "Strength per kg bodyweight", Then: "100 %", Now: fmt.Sprintf("%.0f %%", 100+rel),
			Delta: fmt.Sprintf("%+.1f %%", rel), Tone: toneOf(rel, cpStrengthPct)}, "", "")
	}
	sort.Slice(lifts, func(i, j int) bool { return lifts[i].Pct > lifts[j].Pct })
	for i := 0; i < len(lifts) && len(c.Gainers) < 3; i++ {
		if lifts[i].Pct > 0 {
			c.Gainers = append(c.Gainers, lifts[i])
		}
	}
	for i := len(lifts) - 1; i >= 0 && len(c.Losers) < 3; i-- {
		if lifts[i].Pct < 0 {
			c.Losers = append(c.Losers, lifts[i])
		}
	}

	if a.Volume > 0 && b.Volume > 0 {
		v := pctChange(a.VolumePerKg(), b.VolumePerKg())
		add(CPIndicator{Label: "Volume per kg bodyweight", Then: fmt.Sprintf("%.0f kg/kg", a.VolumePerKg()),
			Now: fmt.Sprintf("%.0f kg/kg", b.VolumePerKg()), Delta: fmt.Sprintf("%+.0f %%", v), Tone: toneOf(v, cpVolumePct),
			Note: "weekly kg × reps ÷ bodyweight"},
			"You move more load per kg bodyweight: keep it up",
			"Less load per kg bodyweight than back then")
	}
	if a.Sets > 0 || b.Sets > 0 {
		v := pctChange(a.Sets, b.Sets)
		if a.Sets == 0 {
			v = 100
		}
		add(CPIndicator{Label: "Hard sets per week", Then: fmt.Sprintf("%.1f", a.Sets), Now: fmt.Sprintf("%.1f", b.Sets),
			Delta: fmt.Sprintf("%+.1f", b.Sets-a.Sets), Tone: toneOf(v, cpSetsPct)},
			"More weekly sets than back then",
			"Fewer weekly sets than back then: the main growth stimulus dropped")
	}
	if a.Sessions > 0 || b.Sessions > 0 {
		d := b.Sessions - a.Sessions
		add(CPIndicator{Label: "Sessions per week", Then: fmt.Sprintf("%.1f", a.Sessions), Now: fmt.Sprintf("%.1f", b.Sessions),
			Delta: fmt.Sprintf("%+.1f", d), Tone: toneOf(d, cpSessionsDelta)},
			"Training more often", "Training less often than back then")
	}
	if pa, pb := a.ProteinPerKg(), b.ProteinPerKg(); pa != nil && pb != nil {
		d := *pb - *pa
		tone := toneOf(d, cpProteinDelta)
		if tone == "success" && *pb < cpProteinMin {
			tone = "secondary"
		}
		watch := "Less protein per kg than back then"
		if *pb < cpProteinMin {
			if tone == "secondary" {
				tone = "danger"
			}
			watch = fmt.Sprintf("Protein is below %.1f g/kg", cpProteinMin)
		}
		add(CPIndicator{Label: "Protein", Then: fmt.Sprintf("%.1f g/kg", *pa), Now: fmt.Sprintf("%.1f g/kg", *pb),
			Delta: fmt.Sprintf("%+.1f", d), Tone: tone}, "Protein intake up", watch)
	}
	if a.Kcal != nil && b.Kcal != nil {
		add(CPIndicator{Label: "Calories", Then: fmt.Sprintf("%.0f kcal", *a.Kcal), Now: fmt.Sprintf("%.0f kcal", *b.Kcal),
			Delta: fmt.Sprintf("%+.0f", *b.Kcal-*a.Kcal), Tone: "secondary", Note: "context only"}, "", "")
	}
	if a.BodyFat != nil && b.BodyFat != nil && c.SameWeight {
		d := *b.BodyFat - *a.BodyFat
		add(CPIndicator{Label: "Body fat (scale)", Then: fmt.Sprintf("%.1f %%", *a.BodyFat), Now: fmt.Sprintf("%.1f %%", *b.BodyFat),
			Delta: fmt.Sprintf("%+.1f", d), Tone: toneOf(-d, cpBodyFatDelta), Note: "BIA, rough"},
			"Leaner at the same weight", "Higher body fat reading at the same weight")
	}

	for g, now := range b.MuscleSets {
		c.Muscles = append(c.Muscles, MuscleChange{Group: g, Then: a.MuscleSets[g], Now: now})
	}
	for g, was := range a.MuscleSets {
		if _, ok := b.MuscleSets[g]; !ok {
			c.Muscles = append(c.Muscles, MuscleChange{Group: g, Then: was})
		}
	}
	for i, m := range c.Muscles {
		v := pctChange(m.Then, m.Now)
		if m.Then == 0 {
			v = 100
		}
		c.Muscles[i].Tone = toneOf(v, cpSetsPct)
	}
	sort.Slice(c.Muscles, func(i, j int) bool { return c.Muscles[i].Now > c.Muscles[j].Now })

	// "stronger than at …", but "about as strong as at …"
	where := func(word string) string {
		if !c.SameWeight {
			return fmt.Sprintf("%s at the previous checkpoint (%+.1f kg)", word, c.WeightDelta)
		}
		return fmt.Sprintf("%s at %.1f kg on %s", word, a.WeightKg, ref.Date())
	}
	switch {
	case !hasStrength:
		c.Headline = "Not enough shared exercises to compare strength"
	case strength >= cpStrengthPct:
		c.Tone, c.Headline = "success", "Progressing: stronger "+where("than")
	case strength <= -cpStrengthPct:
		c.Tone, c.Headline = "danger", "Regressing: weaker "+where("than")
	case len(c.Watch) > len(c.Keep):
		c.Tone, c.Headline = "warning", "Stalling: same strength but less training "+where("than")
	default:
		c.Tone, c.Headline = "info", "Holding: about as strong "+where("as")
	}
	return c
}
