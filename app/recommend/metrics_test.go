package recommend

import (
	"math"
	"testing"
	"time"
)

func TestLinearSlope(t *testing.T) {
	s, ok := linearSlope([]float64{0, 1, 2, 3}, []float64{1, 3, 5, 7})
	if !ok || math.Abs(s-2) > 1e-9 {
		t.Errorf("slope = %v, %v; want 2", s, ok)
	}
	if _, ok := linearSlope([]float64{1, 1}, []float64{1, 2}); ok {
		t.Error("identical x must not give a slope")
	}
	if _, ok := linearSlope([]float64{1}, []float64{1}); ok {
		t.Error("one point must not give a slope")
	}
}

func TestEpley(t *testing.T) {
	if got := epley(100, 10); math.Abs(got-133.333) > 0.01 {
		t.Errorf("epley(100,10) = %v", got)
	}
	if got := epley(100, 1); got != 100 {
		t.Errorf("epley(100,1) = %v", got)
	}
	if got := epley(0, 5); got != 0 {
		t.Errorf("epley(0,5) = %v", got)
	}
}

func TestNutritionCompleteness(t *testing.T) {
	in := Input{Now: testNow}
	for i := 1; i <= 14; i++ {
		kcal := 2000.0
		if i%2 == 0 {
			kcal = 300 // below MinLoggedKcal: a partial day, not counted
		}
		in.Nutrition = append(in.Nutrition, NutritionDay{Date: dateKey(testNow.Add(-time.Duration(i)*day), time.UTC), Kcal: kcal, ProteinG: 150})
	}
	// Today's partial entry is ignored.
	in.Nutrition = append(in.Nutrition, NutritionDay{Date: dateKey(testNow, time.UTC), Kcal: 5000})
	m := computeMetrics(in, DefaultConfig())
	if m.LoggedDays != 7 || math.Abs(m.Completeness-0.5) > 1e-9 {
		t.Errorf("logged=%d completeness=%v, want 7 / 0.5", m.LoggedDays, m.Completeness)
	}
	if m.AvgKcal != 2000 || m.AvgProteinG != 150 {
		t.Errorf("averages over logged days: kcal=%v protein=%v", m.AvgKcal, m.AvgProteinG)
	}
}

func TestZeroBodyValuesAreMissing(t *testing.T) {
	in := Input{Now: testNow}
	for i := 0; i < 20; i++ {
		in.Body = append(in.Body, BodyPoint{At: testNow.Add(-time.Duration(i) * day), WeightKg: 80, BodyFatPct: 0})
	}
	m := computeMetrics(in, DefaultConfig())
	if m.BodyFatTrendPct != 0 || m.BodyFatValid {
		t.Errorf("zero body fat must count as missing: %+v", m)
	}
	if !m.RateValid || math.Abs(m.RatePctPerWeek) > 1e-9 {
		t.Errorf("flat weight should give a valid 0 rate, got %v (%v)", m.RatePctPerWeek, m.RateValid)
	}
}

func TestStrengthIndexNeedsEnoughExercises(t *testing.T) {
	s := defaultScenario()
	in := s.build()
	var only2 []SetEntry
	for _, e := range in.Sets {
		if e.ExerciseID != 3 {
			only2 = append(only2, e)
		}
	}
	in.Sets = only2
	if m := computeMetrics(in, DefaultConfig()); m.StrengthValid {
		t.Errorf("2 exercises must not produce a strength index")
	}
}

func TestStrengthIndexSign(t *testing.T) {
	for _, pct := range []float64{-2, 2} {
		s := defaultScenario()
		s.strengthPct = pct
		m := computeMetrics(s.build(), DefaultConfig())
		if !m.StrengthValid || math.Signbit(m.StrengthPctPerWeek) != math.Signbit(pct) {
			t.Errorf("strength %v%%/wk → index %v (valid %v)", pct, m.StrengthPctPerWeek, m.StrengthValid)
		}
	}
}

func TestAdaptiveTDEE(t *testing.T) {
	s := defaultScenario()
	m := computeMetrics(s.build(), DefaultConfig())
	if !m.TDEEValid {
		t.Fatal("TDEE should be valid with complete logging")
	}
	// 0.6 %/wk of ~85 kg ≈ 0.073 kg/day × 7700 ≈ 560 kcal on top of 2400 intake.
	if m.TDEE < 2800 || m.TDEE > 3150 {
		t.Errorf("TDEE = %.0f, want ~2960", m.TDEE)
	}
	s.loggedFrac = 0.5
	if m := computeMetrics(s.build(), DefaultConfig()); m.TDEEValid {
		t.Error("TDEE must be invalid with 50 % logging")
	}
}

func TestStrengthIgnoresHolds(t *testing.T) {
	cfg := DefaultConfig()
	today := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	in := Input{Now: today}
	for i := 0; i < 6; i++ { // a 5 s hold on enough days to qualify, were it an e1RM
		d := today.AddDate(0, 0, -7*i).Format("2006-01-02")
		in.Sets = append(in.Sets, SetEntry{Date: d, ExerciseID: 458, WeightKg: 90, Reps: 5, Timed: true})
	}
	m := Metrics{}
	computeStrength(&m, in, cfg, time.UTC, today)
	if m.StrengthExercises != 0 {
		t.Errorf("holds must not count as strength exercises, got %d", m.StrengthExercises)
	}
	for i := range in.Sets {
		in.Sets[i].Timed = false
	}
	m = Metrics{}
	computeStrength(&m, in, cfg, time.UTC, today)
	if m.StrengthExercises != 1 {
		t.Fatalf("control: the same sets as repetitions must count, got %d", m.StrengthExercises)
	}
}
