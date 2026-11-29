package recommend

import "testing"

func goodResult() Result {
	return Result{
		Phase:      PhaseDeficit,
		TargetBand: TargetBand{MinPctPerWeek: 0.5, MaxPctPerWeek: 1.0},
		Verdict:    Verdict{Code: VerdictFatLossLeanKept, Label: "Fat loss, lean mass kept"},
		Metrics: Metrics{
			WeighIns14: 10, RateValid: true, TrendValid: true, LossPctPerWeek: 0.7,
			LoggedDays: 14, Completeness: 1, NutritionValid: true, ProteinGPerKg: 2.0, AvgProteinG: 170, TrendWeightKg: 85, FatPctKcal: 28, FatGPerKg: 0.9, CarbsGPerKg: 3.5,
			FFMEstimateValid: true, FFMEstimateKg: 70, KcalPerKgFFM: 34,
			StrengthValid: true, StrengthPctPerWeek: 0.5,
			AdherenceValid: true, SessionAdherence: 1, SessionsPerWeek: 4,
			SetsPerMuscleWeek: map[string]float64{"chest": 12}, MuscleFrequencyWeek: map[string]float64{"chest": 2},
			CheckinCount: 3, DaysSinceWaist: 7,
		},
	}
}

func TestScorePerfect(t *testing.T) {
	sc := ScoreOf(goodResult(), DefaultConfig())
	if sc.Score != 100 || sc.Grade != "On track" || len(sc.Gaps()) != 0 {
		t.Fatalf("got %d %q gaps=%v", sc.Score, sc.Grade, sc.Gaps())
	}
	total := 0.0
	for _, c := range sc.Checks {
		total += c.Max
	}
	if total != 100 {
		t.Fatalf("max points = %v, want 100", total)
	}
}

func TestScoreMissingDataCosts(t *testing.T) {
	r := goodResult()
	r.Metrics.WeighIns14, r.Metrics.RateValid = 2, false
	r.Verdict = Verdict{Code: VerdictInsufficient}
	r.Metrics.DaysSinceWaist = -1
	sc := ScoreOf(r, DefaultConfig())
	// Lost: weigh-ins 2.5, rate 15, composition 7, waist 5.
	if sc.Score != 70 {
		t.Fatalf("score = %d, want 70", sc.Score)
	}
	if sc.Coverage != 0.78 {
		t.Fatalf("coverage = %v", sc.Coverage)
	}
	if g := sc.Gaps(); g[0].Name != "Rate of change" || g[0].Status != CheckNoData {
		t.Fatalf("biggest gap = %+v", g[0])
	}
}

func TestScoreNotMeasurable(t *testing.T) {
	sc := ScoreOf(Result{Phase: PhaseDeficit, Metrics: Metrics{DaysSinceWaist: -1}}, DefaultConfig())
	if sc.Grade != "Not measurable" || sc.Score > 10 {
		t.Fatalf("got %d %q", sc.Score, sc.Grade)
	}
}

func TestScoreTooFastLoss(t *testing.T) {
	r := goodResult()
	r.Metrics.LossPctPerWeek = 1.5 // 0.5 above max safe 1.0 → rate scores 0
	sc := ScoreOf(r, DefaultConfig())
	for _, c := range sc.Checks {
		if c.Name == "Rate of change" && c.Status != CheckMissed {
			t.Fatalf("rate check = %+v", c)
		}
	}
}

func TestScoreDeficitProteinUsesFFM(t *testing.T) {
	r := goodResult()
	r.Metrics.AvgProteinG = 136 // 1.6 g/kg BW: enough in maintenance, short of 2.3 g/kg FFM (161 g) in a deficit
	check := func(res Result) Check {
		for _, c := range ScoreOf(res, DefaultConfig()).Checks {
			if c.Name == "Protein" {
				return c
			}
		}
		t.Fatal("no protein check")
		return Check{}
	}
	if c := check(r); c.Status != CheckPartial {
		t.Fatalf("deficit: %+v", c)
	}
	r.Phase = PhaseMaintenance
	if c := check(r); c.Status != CheckMet {
		t.Fatalf("maintenance: %+v", c)
	}
}

func TestScoreFatBands(t *testing.T) {
	cases := []struct {
		pct, gkg float64
		want     string
	}{{28, 0.9, CheckMet}, {15, 0.6, CheckPartial}, {9, 0.3, CheckMissed}, {45, 1.4, CheckPartial}}
	for _, c := range cases {
		r := goodResult()
		r.Metrics.FatPctKcal, r.Metrics.FatGPerKg = c.pct, c.gkg
		for _, ch := range ScoreOf(r, DefaultConfig()).Checks {
			if ch.Name == "Dietary fat" && ch.Status != c.want {
				t.Errorf("fat %.0f%%/%.1f g/kg: %s, want %s", c.pct, c.gkg, ch.Status, c.want)
			}
		}
	}
}

func TestScoreCarbsDependOnTrainingSignal(t *testing.T) {
	carbs := func(r Result) Check {
		for _, c := range ScoreOf(r, DefaultConfig()).Checks {
			if c.Name == "Carbs for training" {
				return c
			}
		}
		t.Fatal("no carbs check")
		return Check{}
	}
	r := goodResult()
	r.Metrics.CarbsGPerKg = 2.0 // high protein, moderate carbs, strength fine: no penalty
	if c := carbs(r); c.Status != CheckMet {
		t.Fatalf("moderate carbs, no signal: %+v", c)
	}
	r.Metrics.StrengthPctPerWeek = -2 // strength dropping: now needs 3 g/kg
	if c := carbs(r); c.Status != CheckPartial {
		t.Fatalf("strength down: %+v", c)
	}
	r = goodResult()
	r.Metrics.CarbsGPerKg = 2.0
	r.Metrics.SetsPerMuscleWeek = map[string]float64{"chest": 24}
	r.Metrics.MuscleFrequencyWeek = map[string]float64{"chest": 2} // 12 sets per session
	if c := carbs(r); c.Status != CheckPartial {
		t.Fatalf("high volume: %+v", c)
	}
	r = goodResult()
	r.Metrics.CarbsGPerKg = 0.4 // ketogenic range
	if c := carbs(r); c.Status != CheckMissed {
		t.Fatalf("keto range: %+v", c)
	}
}
