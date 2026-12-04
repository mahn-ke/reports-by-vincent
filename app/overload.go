package main

import (
	"math"
	"slices"
	"sort"
	"strings"
)

// Progressive overload as in the wger app (ViMaSter/wger-flutter,
// lib/features/routines/progressive_overload.dart), so a day the app's suggestions were followed
// on shows as overloaded here:
//
//   - Each exercise is compared with its own previous session, not with the previous day of a type.
//   - Volume per set is weight × repetitions, or the repetitions for sets without weight.
//   - The baseline is the first N sets of the previous session, N being the sets planned for the
//     exercise today (all sets when unknown), so extra sets done last time don't raise the bar.
//     Today counts every set, extra sets included.
//   - Overload is strictly more volume than the baseline (with a tolerance for float noise).
//
// Days are then scored by muscle group: every exercise adds its volume and baseline to each of its
// primary muscles (its category when wger lists no muscles). A group is overloaded when its volume
// beats its baseline. A day is green when every group was overloaded, yellow when at least half
// were, red when fewer than half were. A day where every group repeated its baseline exactly is
// yellow too (identical, nothing lost).

// Tolerance for floating point noise, as in the app.
const overloadEpsilon = 1e-9

const (
	statusUp      = "up"      // every muscle group overloaded (green); per exercise/group: beat baseline
	statusPartial = "partial" // at least half of the groups overloaded (yellow)
	statusSame    = "same"    // every group exactly at its baseline (yellow); per exercise/group: equal
	statusDown    = "down"    // fewer than half of the groups overloaded (red); per exercise/group: below
	statusFirst   = "first"   // nothing to compare with yet (neutral)
)

// LoggedSet is one set as the app shows it: weight (0 without) and repetitions.
type LoggedSet struct {
	Weight float64 `json:"w"`
	Reps   int     `json:"r"`
}

type CalendarExercise struct {
	Name         string   `json:"name"`
	Groups       []string `json:"groups"`
	Sets         int      `json:"sets"`
	Reps         int      `json:"reps"`
	Volume       float64  `json:"volume"`
	Unit         string   `json:"unit"`            // kg (weight × reps), reps (every set without weight), kg·s or s (holds)
	Timed        bool     `json:"timed,omitempty"` // a hold: the sets' reps are seconds
	Baseline     *float64 `json:"baseline,omitempty"`
	BaselineSets int      `json:"baselineSets,omitempty"`
	PlannedSets  *int     `json:"plannedSets,omitempty"`
	PrevDate     string   `json:"prevDate,omitempty"`
	Status       string   `json:"status"`
	// The sets of this session and the baseline sets of the previous one (its first N), in order,
	// for the app-style breakdown ("Last time: 3 × (6 × 22.5 kg) + 6 × 17.5 kg = 510 kg").
	CurrentSets  []LoggedSet `json:"currentSets"`
	PreviousSets []LoggedSet `json:"previousSets,omitempty"`
}

// CalendarGroup is one muscle group hit on a day. Volume and Baseline only cover the group's
// exercises that have a previous session; a group without any is "first" and doesn't count
// towards the day's colour.
//
// The group's verdict is the average change of its exercises, each against its own last time
// (Change, in %), so every exercise counts the same whatever its unit: summing volumes let a
// 60 s plank (seconds × bodyweight) outweigh every cable crunch. Days after a programme switch,
// whose exercises have no last time, still compare the group's volume with the most similar day.
type CalendarGroup struct {
	Name     string   `json:"name"`
	Volume   float64  `json:"volume"`
	Baseline float64  `json:"baseline"`
	Change   *float64 `json:"change,omitempty"` // average % change of its exercises
	Status   string   `json:"status"`
	compared bool
	ratioSum float64 // sum of each exercise's volume / its baseline
	ratios   int
}

// SwitchInfo marks the first session of a plan day after a programme switch: its muscle groups are
// compared with the most similar day before the switch, not each exercise with its own last time.
type SwitchInfo struct {
	FromDate    string `json:"fromDate"`
	FromPlanDay string `json:"fromPlanDay,omitempty"`
	FromRoutine int    `json:"fromRoutine,omitempty"`
}

type CalendarDay struct {
	Date        string             `json:"date"`
	Type        string             `json:"type"`   // push | pull | legs | full | upper | ""
	Source      string             `json:"source"` // plan | muscles | session | ""
	PlanDay     string             `json:"planDay,omitempty"`
	Iteration   int                `json:"iteration,omitempty"`
	Volume      float64            `json:"volume"`
	Status      string             `json:"status"`
	GroupsUp    int                `json:"groupsUp"`
	GroupsTotal int                `json:"groupsTotal"`
	Groups      []CalendarGroup    `json:"groups"`
	Exercises   []CalendarExercise `json:"exercises"`
	Switch      *SwitchInfo        `json:"switch,omitempty"`
}

// setVolume is the volume of one set as in the app: weight × repetitions, the repetitions without weight.
func setVolume(weight float64, reps int) float64 {
	if weight == 0 {
		return float64(reps)
	}
	return weight * float64(reps)
}

func compareVolumes(cur, base float64) string {
	switch d := cur - base; {
	case d > overloadEpsilon:
		return statusUp
	case d < -overloadEpsilon:
		return statusDown
	default:
		return statusSame
	}
}

// Exercises with more primary muscles than this, or in the cardio category, train "everything"
// (e.g. the rowing machine) and count towards no group. Same rule as the wger app.
const (
	maxGroupMuscles = 4
	cardioCategory  = "Cardio"
)

// switchCandidates is how many training days before a programme switch are searched for the day
// most similar to the first one after it, as in the app.
const switchCandidates = 14

// muscleLabels rename wger muscles where its names hide that they belong together. The calf has two:
// the gastrocnemius (wger "Calves") works in straight-leg calf raises, the soleus in bent-knee (seated)
// ones (Signorile et al. 2002, J Strength Cond Res 16(3):433-439), so they stay apart but read as calves.
var muscleLabels = map[string]string{"Calves": "Calves (gastrocnemius)", "Soleus": "Calves (soleus)"}

func muscleLabel(m string) string {
	if l, ok := muscleLabels[m]; ok {
		return l
	}
	return m
}

// muscleGroups are the groups an exercise counts towards: its primary muscles, else its category.
// None for cardio and exercises with more than maxGroupMuscles primary muscles.
func muscleGroups(ex WorkoutExercise) []string {
	if ex.Category == cardioCategory {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, m := range ex.Muscles {
		if m = muscleLabel(strings.TrimSpace(m)); m != "" && !seen[m] {
			seen[m] = true
			out = append(out, m)
		}
	}
	if len(out) > maxGroupMuscles {
		return nil
	}
	if len(out) == 0 {
		if ex.Category != "" {
			return []string{ex.Category}
		}
		return []string{"Other"}
	}
	return out
}

// groupOverlap is the Jaccard overlap of two sets of muscle groups, 0 when both are empty.
func groupOverlap(a, b map[string]float64) float64 {
	union := len(a)
	inter := 0
	for g := range b {
		if _, ok := a[g]; ok {
			inter++
		} else {
			union++
		}
	}
	if union == 0 {
		return 0
	}
	return float64(inter) / float64(union)
}

// plannedSets is the number of sets planned for exerciseID on plan day p in iteration it: per slot
// entry the replace-config with the highest iteration up to it (the first one before that), summed
// over the slot entries of that exercise. Nil when the plan has no set count for it.
func plannedSets(p *WorkoutPlanDay, exerciseID, it int) *int {
	if p == nil {
		return nil
	}
	total, found := 0, false
	for _, e := range p.Entries {
		if e.ExerciseID != exerciseID || len(e.Sets) == 0 {
			continue
		}
		// The latest config at or before iteration it; the earliest one if all start later.
		bi := -1
		for i, s := range e.Sets {
			if s.Iteration <= it && (bi < 0 || s.Iteration > e.Sets[bi].Iteration) {
				bi = i
			}
		}
		if bi < 0 {
			bi = 0
			for i, s := range e.Sets {
				if s.Iteration < e.Sets[bi].Iteration {
					bi = i
				}
			}
		}
		if best := e.Sets[bi]; best.Value > 0 {
			total += best.Value
			found = true
		}
	}
	if !found {
		return nil
	}
	return &total
}

// buildCalendar aggregates sets into training days, labels each day's type and scores it with the
// app's overload rules, per muscle group. Days are returned in date order.
func buildCalendar(entries []WorkoutLogEntry, exercises []WorkoutExercise, sessions []WorkoutSession, plans []WorkoutPlanDay) []CalendarDay {
	exByID := make(map[int]WorkoutExercise, len(exercises))
	for _, e := range exercises {
		exByID[e.ID] = e
	}
	sessionName := make(map[string]string, len(sessions))
	for _, s := range sessions {
		sessionName[s.ID] = s.DayName
	}

	type set struct {
		weight float64
		reps   int
	}
	type dayAgg struct {
		sessionType string
		typeSets    map[string]int
		order       []int         // exercise ids in order of their first set
		sets        map[int][]set // per exercise, in logged order
	}
	days := map[string]*dayAgg{}
	timed := map[int]bool{}     // exercises logged as holds (seconds)
	for _, e := range entries { // ordered by date and time logged (API)
		if e.Repetitions <= 0 {
			continue
		}
		d := days[e.Date]
		if d == nil {
			d = &dayAgg{typeSets: map[string]int{}, sets: map[int][]set{}}
			days[e.Date] = d
		}
		if d.sessionType == "" && e.SessionID != nil {
			d.sessionType = dayTypeFromName(sessionName[*e.SessionID])
		}
		if t := exerciseType(exByID[e.ExerciseID]); t != "" {
			d.typeSets[t]++
		}
		if _, ok := d.sets[e.ExerciseID]; !ok {
			d.order = append(d.order, e.ExerciseID)
		}
		d.sets[e.ExerciseID] = append(d.sets[e.ExerciseID], set{e.Weight, e.Repetitions})
		if e.Timed {
			timed[e.ExerciseID] = true
		}
	}

	dates := make([]string, 0, len(days))
	for date := range days {
		dates = append(dates, date)
	}
	sort.Strings(dates)

	lastDate := map[int]string{} // exercise -> date of its previous session
	planVisits := map[int]int{}  // plan day id -> times trained so far (its iteration)

	// Programme switches: the training days so far with their muscle group volumes, the routine
	// of the current run (consecutive plan-matched days of one routine) and where it began.
	type pastDay struct {
		date, planDay string
		routineID     int
		volumes       map[string]float64
	}
	var history []pastDay
	runRoutine, runStart := 0, 0
	runVisited := map[int]bool{} // plan days trained in the current run
	out := make([]CalendarDay, 0, len(dates))
	for _, date := range dates {
		d := days[date]
		// Empty slices, not nil: the page reads .length of both.
		cd := CalendarDay{Date: date, Status: statusFirst, Groups: []CalendarGroup{}, Exercises: []CalendarExercise{}}

		logged := make(map[int]bool, len(d.sets))
		for id := range d.sets {
			logged[id] = true
		}
		var plan *WorkoutPlanDay
		if t, p := planMatch(logged, plans); t != "" {
			cd.Type, cd.Source, cd.PlanDay, plan = t, sourcePlan, p.Name, p
			planVisits[p.DayID]++
			cd.Iteration = planVisits[p.DayID]
		} else if t := muscleDayType(d.typeSets); t != "" {
			cd.Type, cd.Source = t, sourceMuscles
		} else if d.sessionType != "" {
			cd.Type, cd.Source = d.sessionType, sourceSession
		}

		// Today's volume per muscle group, every set
		volumes := map[string]float64{}
		for _, id := range d.order {
			for _, g := range muscleGroups(exByID[id]) {
				for _, s := range d.sets[id] {
					volumes[g] += setVolume(s.weight, s.reps)
				}
			}
		}

		// The first session of a plan day after a programme switch is compared per muscle group
		// with the most similar day before the switch, as in the app
		var switchBase map[string]float64
		if plan != nil {
			if plan.RoutineID != runRoutine {
				// The first run has nothing before it to switch from
				runRoutine, runStart, runVisited = plan.RoutineID, len(history), map[int]bool{}
			}
			if !runVisited[plan.DayID] {
				best, bestOverlap := -1, 0.0
				for i := runStart - 1; i >= 0 && i >= runStart-switchCandidates; i-- {
					if o := groupOverlap(volumes, history[i].volumes); o > bestOverlap+overloadEpsilon {
						best, bestOverlap = i, o
					}
				}
				if best >= 0 {
					h := history[best]
					cd.Switch = &SwitchInfo{FromDate: h.date, FromPlanDay: h.planDay, FromRoutine: h.routineID}
					switchBase = h.volumes
				}
			}
			runVisited[plan.DayID] = true
		}
		past := pastDay{date: date, volumes: volumes}
		if plan != nil {
			past.planDay, past.routineID = plan.Name, plan.RoutineID
		}
		history = append(history, past)

		groupIdx := map[string]int{}
		for _, id := range d.order {
			ex := exByID[id]
			name := ex.Name
			if name == "" {
				name = "Exercise"
			}
			cur := d.sets[id]
			ce := CalendarExercise{Name: name, Groups: muscleGroups(ex), Sets: len(cur), Unit: "reps", Status: statusFirst}
			for _, s := range cur {
				ce.CurrentSets = append(ce.CurrentSets, LoggedSet{round2(s.weight), s.reps})
				ce.Reps += s.reps
				ce.Volume += setVolume(s.weight, s.reps)
				if s.weight != 0 {
					ce.Unit = "kg"
				}
			}
			if timed[id] {
				// Seconds × the load (bodyweight that day plus added weight): the same hold after a
				// bulk is more
				ce.Timed, ce.Unit = true, map[string]string{"kg": "kg·s", "reps": "s"}[ce.Unit]
			}
			cd.Volume += ce.Volume

			group := func(name string) *CalendarGroup {
				i, ok := groupIdx[name]
				if !ok {
					i = len(cd.Groups)
					groupIdx[name] = i
					cd.Groups = append(cd.Groups, CalendarGroup{Name: name, Status: statusFirst})
				}
				return &cd.Groups[i]
			}
			for _, g := range ce.Groups {
				group(g) // every muscle group hit is listed, compared or not
			}

			if prevDate, ok := lastDate[id]; ok {
				prev := days[prevDate].sets[id]
				n := len(prev)
				if ps := plannedSets(plan, id, cd.Iteration); ps != nil {
					ce.PlannedSets = ps
					n = min(n, *ps)
				}
				base := 0.0
				for _, s := range prev[:n] {
					base += setVolume(s.weight, s.reps)
					ce.PreviousSets = append(ce.PreviousSets, LoggedSet{round2(s.weight), s.reps})
				}
				ce.Baseline, ce.BaselineSets, ce.PrevDate = &base, n, prevDate
				ce.Status = compareVolumes(ce.Volume, base)

				if switchBase == nil {
					for _, name := range ce.Groups {
						g := group(name)
						g.Volume += ce.Volume
						g.Baseline += base
						g.compared = true
						if base > 0 {
							g.ratioSum += ce.Volume / base
							g.ratios++
						}
					}
				}
			}
			lastDate[id] = date
			cd.Exercises = append(cd.Exercises, roundExercise(ce))
		}

		if switchBase != nil {
			for i := range cd.Groups {
				g := &cd.Groups[i]
				if base, ok := switchBase[g.Name]; ok && base > 0 {
					g.Volume, g.Baseline, g.compared = volumes[g.Name], base, true
				}
			}
		}

		up, down, total := 0, 0, 0
		for i := range cd.Groups {
			g := &cd.Groups[i]
			if g.compared {
				total++
				g.Status = compareVolumes(g.Volume, g.Baseline)
				if switchBase == nil && g.ratios > 0 {
					avg := g.ratioSum / float64(g.ratios)
					change := round2((avg - 1) * 100)
					g.Change = &change
					g.Status = compareVolumes(avg, 1)
				}
				switch g.Status {
				case statusUp:
					up++
				case statusDown:
					down++
				}
			} else {
				g.Volume = 0
				for _, e := range cd.Exercises { // nothing to compare: show what was done
					if slices.Contains(e.Groups, g.Name) {
						g.Volume += e.Volume
					}
				}
			}
			g.Volume, g.Baseline = round2(g.Volume), round2(g.Baseline)
		}
		cd.GroupsUp, cd.GroupsTotal = up, total
		switch {
		case total == 0:
			cd.Status = statusFirst
		case up == total:
			cd.Status = statusUp
		case up == 0 && down == 0:
			cd.Status = statusSame
		case up*2 >= total:
			cd.Status = statusPartial
		default:
			cd.Status = statusDown
		}
		cd.Volume = round2(cd.Volume)
		out = append(out, cd)
	}
	return out
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }

func roundExercise(ce CalendarExercise) CalendarExercise {
	ce.Volume = round2(ce.Volume)
	if ce.Baseline != nil {
		b := round2(*ce.Baseline)
		ce.Baseline = &b
	}
	return ce
}
