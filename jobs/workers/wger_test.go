package workers

import (
	"encoding/json"
	"testing"
)

// Shapes as served by wger 2.7 (/api/v2/schema): log and session ids are UUID strings,
// weight/repetitions are nullable decimal strings, date is a date-time.
func TestDecodeWger27Shapes(t *testing.T) {
	var logs wgerPage[wgerWorkoutLog]
	if err := json.Unmarshal([]byte(`{"next":null,"results":[
		{"id":"0b6e7a52-8f0d-4c55-9a43-3b8f5f2d1a01","exercise":73,"session":"5c1f2f0e-6d0b-4a0c-bb6c-2a9f3c4d5e60",
		 "date":"2026-11-20T18:04:00+01:00","weight":"62.50","repetitions":"10.00","repetitions_unit":1,"weight_unit":1},
		{"id":"0b6e7a52-8f0d-4c55-9a43-3b8f5f2d1a02","exercise":12,"session":null,
		 "date":"2026-11-20T18:10:00+01:00","weight":null,"repetitions":"12","repetitions_unit":null,"weight_unit":null}]}`), &logs); err != nil {
		t.Fatalf("decode workoutlog page: %v", err)
	}
	l := logs.Results[0]
	if l.ID == "" || l.Session == nil || parseFloat(l.Weight) != 62.5 || int(parseFloat(l.Repetitions)) != 10 {
		t.Errorf("unexpected log decode: %+v", l)
	}
	if parseFloat(logs.Results[1].Weight) != 0 || logs.Results[1].Session != nil {
		t.Errorf("nullable fields not handled: %+v", logs.Results[1])
	}

	var sessions wgerPage[wgerSession]
	if err := json.Unmarshal([]byte(`{"next":null,"results":[
		{"id":"5c1f2f0e-6d0b-4a0c-bb6c-2a9f3c4d5e60","day":4,"datetime_start":"2026-11-20T17:58:00+01:00"},
		{"id":"5c1f2f0e-6d0b-4a0c-bb6c-2a9f3c4d5e61","day":null,"datetime_start":null}]}`), &sessions); err != nil {
		t.Fatalf("decode workoutsession page: %v", err)
	}

	var info wgerExerciseInfo
	if err := json.Unmarshal([]byte(`{"id":73,"category":{"id":11,"name":"Chest"},
		"muscles":[{"id":4,"name":"Pectoralis major","name_en":"Chest"}],
		"translations":[{"language":2,"name":"Bench Press"}]}`), &info); err != nil {
		t.Fatalf("decode exerciseinfo: %v", err)
	}
	if exerciseName(info) != "Bench Press" || info.Category.Name != "Chest" {
		t.Errorf("unexpected exerciseinfo decode: %+v", info)
	}
}

func TestPlanDays(t *testing.T) {
	days := []wgerDay{{ID: 4, Routine: 2, Name: "Pull"}, {ID: 5, Routine: 2, Name: "Full Body", IsRest: true}}
	slots := []wgerSlot{{ID: 10, Day: 4}, {ID: 11, Day: 4}, {ID: 12, Day: 99}}
	entries := []wgerSlotEntry{{ID: 100, Slot: 10, Exercise: 94}, {ID: 101, Slot: 11, Exercise: 158}, {ID: 102, Slot: 11, Exercise: 94}, {ID: 103, Slot: 12, Exercise: 1}}
	four, five, six := 4, 5, 6
	configs := []wgerSetsConfig{
		{SlotEntry: 100, Iteration: 1, Value: &four, Operation: "r"},
		{SlotEntry: 100, Iteration: 3, Value: &five, Operation: "r"},
		{SlotEntry: 101, Iteration: 1, Value: &six, Operation: "r"},
		{SlotEntry: 101, Iteration: 2, Value: &four, Operation: "a"}, // relative: not a planned count
	}
	got := planDays(days, slots, entries, configs)
	if len(got) != 2 {
		t.Fatalf("want 2 days, got %d", len(got))
	}
	if ids := got[0]["exercise_ids"].([]int); len(ids) != 2 || ids[0] != 94 || ids[1] != 158 {
		t.Errorf("pull exercises = %v, want [94 158] (deduplicated, in slot order)", ids)
	}
	pe := got[0]["entries"].([]planEntry)
	if len(pe) != 3 || pe[0].SlotEntryID != 100 || len(pe[0].Sets) != 2 || pe[0].Sets[1] != (planSets{Iteration: 3, Value: 5}) {
		t.Errorf("pull entries = %+v", pe)
	}
	if len(pe[1].Sets) != 1 || pe[1].Sets[0].Value != 6 {
		t.Errorf("relative config should be dropped: %+v", pe[1])
	}
	if ids := got[1]["exercise_ids"].([]int); len(ids) != 0 || got[1]["is_rest"] != true {
		t.Errorf("rest day = %v", got[1])
	}
}

func TestPrimaryMusclesOverride(t *testing.T) {
	const pecDeck = "e797ca42-f9fc-480a-8f48-7f6905978c72"
	if got := primaryMuscles(pecDeck, []string{}); len(got) != 1 || got[0] != "Shoulders" {
		t.Errorf("override not applied: %v", got)
	}
	if got := primaryMuscles(pecDeck, []string{"Trapezius"}); len(got) != 1 || got[0] != "Trapezius" {
		t.Errorf("wger's own muscles must win once present: %v", got)
	}
	if got := primaryMuscles("not-overridden", []string{}); len(got) != 0 {
		t.Errorf("unknown exercise changed: %v", got)
	}
	const overheadTricepsExtension = "c5797bdf-1aa1-4d51-9775-c929ec5a2aaf"
	if got := primaryMuscles(overheadTricepsExtension, []string{"Trapezius"}); len(got) != 1 || got[0] != "Triceps" {
		t.Errorf("a replacing override must win over wger's wrong tags: %v", got)
	}
}

// Override muscle names must be names wger uses, or the calendar would invent new groups.
func TestMuscleOverrideNamesAreWgerMuscles(t *testing.T) {
	wger := map[string]bool{"Biceps": true, "Shoulders": true, "Serratus anterior": true, "Chest": true, "Triceps": true,
		"Abs": true, "Calves": true, "Glutes": true, "Trapezius": true, "Quads": true, "Hamstrings": true, "Lats": true,
		"Brachialis": true, "Obliquus externus abdominis": true, "Soleus": true, "Lower back": true}
	for uuid, o := range muscleOverrides {
		if len(o.Primary) == 0 || len(o.Sources) == 0 {
			t.Errorf("%s (%s): needs primary muscles and sources", o.Name, uuid)
		}
		for _, m := range append(append([]string{}, o.Primary...), o.Secondary...) {
			if !wger[m] {
				t.Errorf("%s: %q is not a wger muscle name", o.Name, m)
			}
		}
	}
}
