package recommend

import (
	"math"
	"strings"
	"testing"
	"time"
)

func ids(rs []Recommendation) []string {
	var out []string
	for _, r := range rs {
		out = append(out, r.ID)
	}
	return out
}

func find(rs []Recommendation, id string) *Recommendation {
	for i := range rs {
		if rs[i].ID == id {
			return &rs[i]
		}
	}
	return nil
}

func all(res Result) []Recommendation {
	var out []Recommendation
	out = append(out, res.Actions...)
	out = append(out, res.Deferred...)
	out = append(out, res.Keep...)
	return append(out, res.Info...)
}

func describe(res Result) string {
	return "actions=" + strings.Join(ids(res.Actions), ",") + " deferred=" + strings.Join(ids(res.Deferred), ",") +
		" keep=" + strings.Join(ids(res.Keep), ",") + " info=" + strings.Join(ids(res.Info), ",") +
		" verdict=" + res.Verdict.Code
}

func TestBaselineHasNoActions(t *testing.T) {
	res := Evaluate(defaultScenario().build(), testConfig())
	if len(res.Actions) != 0 {
		t.Fatalf("clean on-track scenario should need no change: %s", describe(res))
	}
	if res.Verdict.Code != VerdictFatLossLeanKept {
		t.Errorf("verdict = %s, want %s", res.Verdict.Code, VerdictFatLossLeanKept)
	}
	if math.Abs(res.Metrics.LossPctPerWeek-0.6) > 0.1 {
		t.Errorf("loss = %.2f %%/wk, want ~0.6", res.Metrics.LossPctPerWeek)
	}
	if !res.Metrics.StrengthValid || math.Abs(res.Metrics.StrengthPctPerWeek-1) > 0.3 {
		t.Errorf("strength = %.2f (valid %v), want ~1", res.Metrics.StrengthPctPerWeek, res.Metrics.StrengthValid)
	}
}

// where: "action" (must be selected), "keep", "info", "any" (anywhere, incl. deferred).
var catalogueCases = []struct {
	id    string
	where string
	mut   func(s *scenario)
}{
	{"D1", "action", func(s *scenario) { s.issues = []SourceIssue{{Source: "garmin", Reason: "session_expired"}} }},
	{"D2", "action", func(s *scenario) { s.loggedFrac = 0.5 }},
	{"D3", "action", func(s *scenario) { s.weighEvery = 5 }},
	{"D4", "info", func(s *scenario) { s.bfJump = 3 }},
	{"D5", "info", func(s *scenario) { s.noWaist = true }},

	{"E1", "action", func(s *scenario) { s.lossPct = 0.1; s.waistSlope = 0 }},
	{"E2", "action", func(s *scenario) { s.lossPct = 1.4 }},
	{"E3", "keep", func(s *scenario) {}},
	{"E4", "keep", func(s *scenario) { s.lossPct = 0; s.strengthPct = 1.5 }},
	{"E5", "keep", func(s *scenario) {
		s.lossPct = 0
		s.phase = Phase{Kind: PhaseMaintenance, StartedAt: testNow.Add(-14 * day), PrevBlockWeeks: 8}
	}},

	{"M1", "action", func(s *scenario) { s.protein = 100 }},
	{"M2", "keep", func(s *scenario) {}},
	{"M3", "info", func(s *scenario) { s.lossPct = 0.1; s.waistSlope = 0 }},
	{"M4", "action", func(s *scenario) { s.strengthPct = -1.5; s.carbs = 150 }},
	{"M5", "info", func(s *scenario) { s.lossPct = 0.1; s.waistSlope = 0; s.carbs = 500 }},
	{"M6", "action", func(s *scenario) { s.fat = 30 }},
	{"E6", "info", func(s *scenario) { s.kcal = 1500 }},

	{"P1", "action", func(s *scenario) {
		s.phase = Phase{Kind: PhaseDeficit, StartedAt: testNow.Add(-56 * day), BlockStartedAt: testNow.Add(-56 * day)}
	}},
	{"P2", "action", func(s *scenario) { s.checkins = lastN(3, func(c *Checkin) { c.Hunger = 4 }) }},
	{"P3", "action", func(s *scenario) {
		s.phase = Phase{Kind: PhaseDeficit, StartedAt: testNow.Add(-21 * day), BlockStartedAt: testNow.Add(-91 * day)}
	}},
	{"P4", "action", func(s *scenario) {
		s.lossPct = 0
		s.phase = Phase{Kind: PhaseMaintenance, StartedAt: testNow.Add(-70 * day), PrevBlockWeeks: 8}
	}},
	{"P5", "action", func(s *scenario) { s.bodyFat = 11; s.lossPct = 0.4 }},
	{"P6", "info", func(s *scenario) { s.prevBand = 1 }},

	{"T1", "keep", func(s *scenario) {}},
	{"T2", "info", func(s *scenario) { s.strengthPct = 0 }},
	{"T3", "action", func(s *scenario) { s.setsPerEx = 4 }},
	{"T4", "action", func(s *scenario) {
		s.strengthPct = -1.5
		s.checkins = lastN(2, func(c *Checkin) { c.Fatigue = 4 })
	}},
	{"T5", "action", func(s *scenario) { s.deloadWeeks = 9 }},
	{"T6", "action", func(s *scenario) { s.split = true }},
	{"T7", "action", func(s *scenario) {
		s.planned = 1
		s.checkins = lastN(2, func(c *Checkin) { c.Fatigue = 4 })
	}},
	{"T8", "action", func(s *scenario) { s.planned = 4 }},

	{"R1", "action", func(s *scenario) { s.checkins = lastN(2, func(c *Checkin) { c.Sleep = 2 }) }},
	{"R2", "info", func(s *scenario) {
		s.strengthPct = -1.5
		s.checkins = lastN(1, func(c *Checkin) { c.Fatigue = 4 })
	}},
	{"R3", "action", func(s *scenario) { s.checkins = lastN(1, func(c *Checkin) { c.Fatigue = 4; c.Stress = 4 }) }},
}

func TestCatalogueEntriesFire(t *testing.T) {
	for _, tc := range catalogueCases {
		t.Run(tc.id, func(t *testing.T) {
			s := defaultScenario()
			tc.mut(&s)
			res := Evaluate(s.build(), testConfig())
			var list []Recommendation
			switch tc.where {
			case "action":
				list = res.Actions
			case "keep":
				list = res.Keep
			case "info":
				list = res.Info
			default:
				list = all(res)
			}
			r := find(list, tc.id)
			if r == nil {
				t.Fatalf("%s not in %s: %s", tc.id, tc.where, describe(res))
			}
			if r.Detail == "" || r.Title == "" {
				t.Errorf("%s has empty title/detail", tc.id)
			}
		})
	}
}

func TestEveryCatalogueIDHasACase(t *testing.T) {
	covered := map[string]bool{}
	for _, tc := range catalogueCases {
		covered[tc.id] = true
	}
	for _, e := range Catalogue {
		if !covered[e.ID] {
			t.Errorf("catalogue entry %s has no test case", e.ID)
		}
	}
}

func TestCalorieChangesCarryNumbers(t *testing.T) {
	s := defaultScenario()
	s.lossPct, s.waistSlope = 0.1, 0
	res := Evaluate(s.build(), testConfig())
	e1 := find(res.Actions, "E1")
	if e1 == nil {
		t.Fatalf("E1 missing: %s", describe(res))
	}
	if !strings.Contains(e1.Detail, "kcal/day less") || !strings.Contains(e1.Detail, "→ ~2,") {
		t.Errorf("E1 detail lacks concrete numbers: %q", e1.Detail)
	}
}

func TestAtMostTwoActionsOnePerLever(t *testing.T) {
	s := defaultScenario()
	s.protein, s.fat, s.planned, s.setsPerEx = 100, 30, 4, 4
	res := Evaluate(s.build(), testConfig())
	if len(res.Actions) != 2 {
		t.Fatalf("want exactly 2 actions, got %s", describe(res))
	}
	if len(res.Deferred) == 0 {
		t.Errorf("expected the extra actions to be deferred: %s", describe(res))
	}
	seen := map[string]bool{}
	for _, a := range append(append([]Recommendation(nil), res.Actions...), res.Deferred...) {
		if seen[a.Lever] {
			t.Errorf("lever %s used twice: %s", a.Lever, describe(res))
		}
		seen[a.Lever] = true
	}
	// Tier order: macros before training.
	if res.Actions[0].Category != "macros" {
		t.Errorf("first action should be macros: %s", describe(res))
	}
}

func TestHeldLeverIsSkipped(t *testing.T) {
	s := defaultScenario()
	s.lossPct, s.waistSlope = 0.1, 0
	s.holds = []Hold{{Lever: "calories", Until: testNow.Add(7 * day)}}
	if res := Evaluate(s.build(), testConfig()); find(res.Actions, "E1") != nil {
		t.Errorf("E1 should be held: %s", describe(res))
	}
	s.holds = []Hold{{Lever: "calories", Until: testNow.Add(-day)}}
	if res := Evaluate(s.build(), testConfig()); find(res.Actions, "E1") == nil {
		t.Errorf("expired hold should not block E1: %s", describe(res))
	}
}

func TestDataGates(t *testing.T) {
	t.Run("too few weigh-ins pause energy", func(t *testing.T) {
		s := defaultScenario()
		s.lossPct, s.waistSlope, s.weighEvery = 0.1, 0, 5
		res := Evaluate(s.build(), testConfig())
		for _, id := range []string{"E1", "E2", "E3", "E4"} {
			if find(all(res), id) != nil {
				t.Errorf("%s should be gated: %s", id, describe(res))
			}
		}
	})
	t.Run("poor logging pauses calories and macros", func(t *testing.T) {
		s := defaultScenario()
		s.lossPct, s.waistSlope, s.loggedFrac, s.protein = 0.1, 0, 0.5, 100
		res := Evaluate(s.build(), testConfig())
		for _, id := range []string{"E1", "M1", "M2"} {
			if find(all(res), id) != nil {
				t.Errorf("%s should be gated: %s", id, describe(res))
			}
		}
	})
	t.Run("broken wger pauses training", func(t *testing.T) {
		s := defaultScenario()
		s.setsPerEx = 4
		s.issues = []SourceIssue{{Source: "wger", Reason: "reconnect"}}
		res := Evaluate(s.build(), testConfig())
		for _, id := range []string{"T1", "T3"} {
			if find(all(res), id) != nil {
				t.Errorf("%s should be gated: %s", id, describe(res))
			}
		}
		if d := find(res.Actions, "D1"); d == nil || d.Link != "/fix/wger" {
			t.Errorf("D1 with /fix/wger link expected: %s", describe(res))
		}
	})
}

func TestSingleBadCheckinDoesNotCutVolume(t *testing.T) {
	s := defaultScenario()
	s.strengthPct = -1.5
	s.checkins = lastN(1, func(c *Checkin) { c.Fatigue = 5 })
	res := Evaluate(s.build(), testConfig())
	if find(all(res), "T4") != nil {
		t.Errorf("one bad check-in must not cut volume: %s", describe(res))
	}
	if find(res.Info, "R2") == nil {
		t.Errorf("R2 expected: %s", describe(res))
	}
}

func TestRecoveryBlocksCalorieCut(t *testing.T) {
	s := defaultScenario()
	s.lossPct, s.waistSlope = 0.1, 0
	s.checkins = lastN(2, func(c *Checkin) { c.Sleep = 1 })
	res := Evaluate(s.build(), testConfig())
	if find(all(res), "E1") != nil {
		t.Errorf("no calorie cut while sleep is poor: %s", describe(res))
	}
}

func TestPhaseChangeReplacesCalorieAdvice(t *testing.T) {
	s := defaultScenario()
	s.lossPct, s.waistSlope = 0.1, 0
	s.phase = Phase{Kind: PhaseDeficit, StartedAt: testNow.Add(-56 * day), BlockStartedAt: testNow.Add(-56 * day)}
	res := Evaluate(s.build(), testConfig())
	if find(res.Actions, "P1") == nil || find(all(res), "E1") != nil || find(res.Keep, "E5") == nil {
		t.Errorf("diet break should replace the calorie cut with eat-at-maintenance: %s", describe(res))
	}
}

func TestBandHysteresis(t *testing.T) {
	cfg := testConfig()
	s := defaultScenario()
	s.bodyFat = 19.7
	s.prevBand = 1
	if b := Evaluate(s.build(), cfg).TargetBand; b.Band != 1 {
		t.Errorf("19.7 %% with previous band 1 should stay in band 1 (hysteresis), got %d", b.Band)
	}
	s.prevBand = 0
	if b := Evaluate(s.build(), cfg).TargetBand; b.Band != 2 {
		t.Errorf("19.7 %% without history should be band 2, got %d", b.Band)
	}
	cfg.Sex = ""
	if b := Evaluate(s.build(), cfg).TargetBand; b.Source != "flat" || math.Abs((b.MinPctPerWeek+b.MaxPctPerWeek)/2-0.5) > 1e-9 {
		t.Errorf("unknown sex should use the flat 0.5 %%/wk band, got %+v", b)
	}
}

func TestCatalogueRefsExist(t *testing.T) {
	known := map[int]bool{}
	for i, r := range References {
		if r.N != i+1 {
			t.Errorf("reference %d is numbered %d", i+1, r.N)
		}
		known[r.N] = true
	}
	if len(References) != 38 {
		t.Errorf("want 38 references, got %d", len(References))
	}
	for _, e := range Catalogue {
		for _, n := range e.Refs {
			if !known[n] {
				t.Errorf("%s cites unknown reference %d", e.ID, n)
			}
		}
	}
	for _, v := range []Verdict{classify(Metrics{}, TargetBand{}, testConfig())} {
		for _, n := range v.Refs {
			if !known[n] {
				t.Errorf("verdict cites unknown reference %d", n)
			}
		}
	}
}

func TestSuperscript(t *testing.T) {
	if got := Superscript([]int{1, 4}); got != "¹˒⁴" {
		t.Errorf("got %q", got)
	}
	if got := Superscript([]int{16, 32}); got != "¹⁶˒³²" {
		t.Errorf("got %q", got)
	}
}

func TestVerdicts(t *testing.T) {
	cases := []struct {
		name string
		mut  func(s *scenario)
		want string
	}{
		{"lean loss risk", func(s *scenario) { s.lossPct = 1.4; s.strengthPct = -1.5 }, VerdictLeanLossRisk},
		{"recomposition", func(s *scenario) { s.lossPct = 0; s.strengthPct = 1.5 }, VerdictRecomposition},
		{"no deficit", func(s *scenario) { s.lossPct = 0; s.waistSlope = 0 }, VerdictNoDeficit},
		{"fat gain", func(s *scenario) { s.lossPct = -0.5; s.waistSlope = 0.3 }, VerdictFatGain},
		{"lean gain", func(s *scenario) { s.lossPct = -0.5; s.waistSlope = 0; s.strengthPct = 1.5 }, VerdictLeanGain},
		{"insufficient", func(s *scenario) { s.weighEvery = 7 }, VerdictInsufficient},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := defaultScenario()
			tc.mut(&s)
			if got := Evaluate(s.build(), testConfig()).Verdict.Code; got != tc.want {
				t.Errorf("verdict = %s, want %s", got, tc.want)
			}
		})
	}
}

func TestEmptyInputDoesNotPanic(t *testing.T) {
	res := Evaluate(Input{Now: time.Now()}, DefaultConfig())
	if res.Verdict.Code != VerdictInsufficient {
		t.Errorf("verdict = %s", res.Verdict.Code)
	}
	if len(res.Actions) > 2 {
		t.Errorf("too many actions: %v", ids(res.Actions))
	}
}

func TestStressAndFatigueIsNotDismissedAsOneOff(t *testing.T) {
	s := defaultScenario()
	s.checkins = lastN(1, func(c *Checkin) { c.Fatigue = 4; c.Stress = 4 })
	res := Evaluate(s.build(), testConfig())
	if find(res.Actions, "R3") == nil || find(all(res), "R2") != nil {
		t.Errorf("R3 without R2 expected: %s", describe(res))
	}
}
