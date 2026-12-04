package main

import (
	"context"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Sets whose load depends on bodyweight are converted to the load moved before any page uses them
// (workoutEntries), so volume, e1RM, overload, checkpoints, insights and focus all see the working load:
//
//   - Assisted exercises (assisted dip or pull-up machines) are logged with the machine setting, the
//     counterweight that helps. The load is bodyweight that day minus it: 20 kg of assistance at 90 kg
//     is a set of dips at 70 kg. wger has no such setting, so which exercises are assisted is chosen on
//     the settings page.
//   - Bodyweight sets (wger's "Body Weight" unit, e.g. the plank) carry the weight added on top. The
//     load is bodyweight that day plus it, so the same 60 s plank after a bulk counts as more.

// defaultAssisted is used until the settings page stores a choice: Dips (wger 194) and Pull-ups (wger 475),
// both logged on the assisted machine (the same 7 kg steps).
var defaultAssisted = map[int]bool{194: true, 475: true}

// assistedNone is the stored value for "no assisted exercises", since an empty value removes a setting.
const assistedNone = "none"

// profileAssisted is the set of exercise ids logged as machine assistance.
func profileAssisted() map[int]bool {
	profile.RLock()
	v, ok := profile.stored["assisted"]
	profile.RUnlock()
	if !ok {
		return defaultAssisted
	}
	return parseAssisted(v)
}

func parseAssisted(v string) map[int]bool {
	out := map[int]bool{}
	if v == assistedNone {
		return out
	}
	for _, s := range strings.Split(v, ",") {
		if id, err := strconv.Atoi(strings.TrimSpace(s)); err == nil && id > 0 {
			out[id] = true
		}
	}
	return out
}

func formatAssisted(ids []int) string {
	if len(ids) == 0 {
		return assistedNone
	}
	sort.Ints(ids)
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = strconv.Itoa(id)
	}
	return strings.Join(parts, ",")
}

// bodyweightOn returns the latest weigh-in on or before date (YYYY-MM-DD), else the earliest one after it,
// 0 without weigh-ins. weighIns must be sorted by time.
func bodyweightOn(weighIns []BodyMeasurement, date string) float64 {
	end, err := time.Parse("2006-01-02", date)
	if err != nil || len(weighIns) == 0 {
		return 0
	}
	end = end.AddDate(0, 0, 1) // the whole day
	i := sort.Search(len(weighIns), func(i int) bool { return !weighIns[i].MeasuredAt.Before(end) })
	if i > 0 {
		return weighIns[i-1].Weight
	}
	return weighIns[0].Weight
}

// applyLoads returns entries with assisted and bodyweight sets turned into their working load: bodyweight
// that day minus the logged assistance (at least 0), or plus the added weight. Without any weigh-in an
// assisted set's load is unknown and counts by its repetitions (weight 0); a bodyweight set keeps its
// added weight. The input is not changed.
func applyLoads(entries []WorkoutLogEntry, body []BodyMeasurement, assisted map[int]bool) []WorkoutLogEntry {
	var weighIns []BodyMeasurement
	for _, b := range body {
		if b.Weight > 0 {
			weighIns = append(weighIns, b)
		}
	}
	sort.Slice(weighIns, func(i, j int) bool { return weighIns[i].MeasuredAt.Before(weighIns[j].MeasuredAt) })
	out := make([]WorkoutLogEntry, len(entries))
	copy(out, entries)
	for i, e := range out {
		switch {
		case assisted[e.ExerciseID]:
			if bw := bodyweightOn(weighIns, e.Date); bw > 0 {
				out[i].Weight = max(0, bw-e.Weight)
			} else {
				out[i].Weight = 0
			}
		case e.Bodyweight:
			out[i].Weight = bodyweightOn(weighIns, e.Date) + e.Weight
		}
	}
	return out
}

// workoutEntries loads the logged sets with assisted sets turned into their working load. body may be
// passed when the caller loads it anyway; nil loads it.
func (a *App) workoutEntries(ctx context.Context, body []BodyMeasurement) []WorkoutLogEntry {
	var entries []WorkoutLogEntry
	a.apiGet(ctx, "/internal/workout/entries", &entries)
	if body == nil {
		a.apiGet(ctx, "/internal/body", &body)
	}
	return applyLoads(entries, body, profileAssisted())
}
