package main

import (
	"context"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Assisted exercises (assisted dip or pull-up machines) are logged with the machine setting: the
// counterweight that works against you, not the load you move. The load is your bodyweight on that day
// minus the counterweight, so 20 kg of assistance at 90 kg is a set of dips at 70 kg. Every page converts
// the logged sets this way before using them (effectiveEntries), so volume, e1RM, overload, checkpoints,
// insights and focus all see the working load.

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

// applyAssisted returns entries with the sets of assisted exercises turned into their working load:
// bodyweight that day minus the logged assistance, at least 0. Without any weigh-in the load is unknown and
// the set counts by its repetitions (weight 0), like a bodyweight set. The input is not changed.
func applyAssisted(entries []WorkoutLogEntry, body []BodyMeasurement, assisted map[int]bool) []WorkoutLogEntry {
	if len(assisted) == 0 {
		return entries
	}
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
		if !assisted[e.ExerciseID] {
			continue
		}
		bw := bodyweightOn(weighIns, e.Date)
		if bw == 0 {
			out[i].Weight = 0
			continue
		}
		out[i].Weight = max(0, bw-e.Weight)
	}
	return out
}

// workoutEntries loads the logged sets with assisted sets turned into their working load. body may be
// passed when the caller loads it anyway; nil loads it.
func (a *App) workoutEntries(ctx context.Context, body []BodyMeasurement) []WorkoutLogEntry {
	var entries []WorkoutLogEntry
	a.apiGet(ctx, "/internal/workout/entries", &entries)
	assisted := profileAssisted()
	if len(assisted) == 0 {
		return entries
	}
	if body == nil {
		a.apiGet(ctx, "/internal/body", &body)
	}
	return applyAssisted(entries, body, assisted)
}
