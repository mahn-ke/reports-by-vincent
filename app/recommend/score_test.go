package recommend

import "testing"

func goodResult() Result {
	return Result{
		Phase:      PhaseDeficit,
		TargetBand: TargetBand{MinPctPerWeek: 0.5, MaxPctPerWeek: 1.0},
		Verdict:    Verdict{Code: VerdictFatLossLeanKept, Label: "Fat loss, lean mass kept"},
		Metrics: Metrics{
			WeighIns14: 10, RateValid: true, TrendValid: true, LossPctPerWeek: 0.7,
			LoggedDays: 14, Completeness: 1, NutritionValid: true, ProteinGPerKg: 2.0, FatPctKcal: 28, FatGPerKg: 0.9,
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
	// Lost: weigh-ins 2.5, rate 15, composition 10, waist 5.
	if sc.Score != 67 {
		t.Fatalf("score = %d, want 67", sc.Score)
	}
	if sc.Coverage != 0.75 {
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
