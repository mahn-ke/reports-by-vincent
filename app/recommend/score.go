package recommend

import (
	"fmt"
	"math"
	"sort"
	"strings"
)

// Check statuses.
const (
	CheckMet     = "met"
	CheckPartial = "partial"
	CheckMissed  = "missed"
	CheckNoData  = "no_data"
)

// Check is one scored behaviour or outcome.
type Check struct {
	Area   string  `json:"area"` // tracking | outcome | nutrition | training | recovery
	Name   string  `json:"name"`
	Detail string  `json:"detail"`
	Status string  `json:"status"`
	Points float64 `json:"points"` // earned
	Max    float64 `json:"max"`
	Refs   []int   `json:"refs"`
}

// Scorecard rates how well the current approach is working, 0–100.
//
// It is deliberately strict:
//   - Tracking checks score missing data as a miss: what isn't measured can't be managed, and
//     the engine can't tell you anything useful without it.
//   - Outcome checks without data score zero but stay in the total, capped at Coverage: a
//     plan whose results nobody can see is not a plan that's working.
//   - Partial credit is linear between a floor and the target, never rounded up.
type Scorecard struct {
	Score    int     `json:"score"`
	Grade    string  `json:"grade"`
	Summary  string  `json:"summary"`
	Coverage float64 `json:"coverage"` // share of points backed by data (0–1)
	Checks   []Check `json:"checks"`
}

// Met returns the checks that are fully met.
func (s Scorecard) Met() []Check { return s.filter(CheckMet) }

// Gaps returns partial, missed and no-data checks, biggest point loss first.
func (s Scorecard) Gaps() []Check {
	var out []Check
	for _, c := range s.Checks {
		if c.Status != CheckMet {
			out = append(out, c)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Max-out[i].Points > out[j].Max-out[j].Points })
	return out
}

func (s Scorecard) filter(status string) []Check {
	var out []Check
	for _, c := range s.Checks {
		if c.Status == status {
			out = append(out, c)
		}
	}
	return out
}

// Lost is the number of points a check did not earn.
func (c Check) Lost() float64 { return c.Max - c.Points }

// linear returns 0 at floor, 1 at target (either direction), clamped.
func linear(v, floor, target float64) float64 {
	if target == floor {
		if v >= target {
			return 1
		}
		return 0
	}
	return clamp((v-floor)/(target-floor), 0, 1)
}

func scored(area, name string, max, frac float64, detail string, refs ...int) Check {
	frac = clamp(frac, 0, 1)
	status := CheckPartial
	switch {
	case frac >= 0.999:
		status = CheckMet
	case frac <= 0.001:
		status = CheckMissed
	}
	return Check{Area: area, Name: name, Detail: detail, Status: status, Points: math.Floor(max*frac*10) / 10, Max: max, Refs: refs}
}

func noData(area, name string, max float64, detail string, refs ...int) Check {
	return Check{Area: area, Name: name, Detail: detail, Status: CheckNoData, Max: max, Refs: refs}
}

// ScoreOf builds the scorecard from a stored result, so old runs can be scored too.
func ScoreOf(res Result, cfg Config) Scorecard {
	m, band, v := res.Metrics, res.TargetBand, res.Verdict
	var cs []Check

	// ── Tracking (20) ────────────────────────────────────────────────────────────
	cs = append(cs, scored("tracking", "Weigh-ins", 5, linear(float64(m.WeighIns14), 0, float64(cfg.MinWeighIns14)),
		fmt.Sprintf("%d in 14 days (target ≥%d).", m.WeighIns14, cfg.MinWeighIns14), 16, 17))
	cs = append(cs, scored("tracking", "Food logging", 10, linear(m.Completeness, 0.3, cfg.MinCompleteness),
		fmt.Sprintf("%d of %d days logged (target ≥%.0f %%).", m.LoggedDays, cfg.NutritionWindow, cfg.MinCompleteness*100), 26))
	switch {
	case m.DaysSinceWaist < 0:
		cs = append(cs, scored("tracking", "Waist measurement", 5, 0, "Never measured.", 27))
	default:
		cs = append(cs, scored("tracking", "Waist measurement", 5,
			linear(m.DaysSinceWaist, float64(2*cfg.WaistReminderDay), float64(cfg.WaistReminderDay)),
			fmt.Sprintf("Last one %.0f days ago (target ≤%d).", m.DaysSinceWaist, cfg.WaistReminderDay), 27))
	}

	// ── Outcome (35) ─────────────────────────────────────────────────────────────
	phase := res.Phase
	if !m.RateValid {
		cs = append(cs, noData("outcome", "Rate of change", 15, "Unknown: not enough weigh-ins for a trend.", 1, 2))
	} else if phase == PhaseDeficit || phase == PhaseRecomp || phase == "" {
		loss, lo, hi := m.LossPctPerWeek, band.MinPctPerWeek, band.MaxPctPerWeek
		frac := 1.0
		switch {
		case loss < lo:
			frac = linear(loss, 0, lo) // gaining or flat scores 0
		case loss > hi:
			frac = linear(loss, cfg.MaxSafeLossPct+0.5, hi) // too fast costs too, 0 at max+0.5
		}
		if v.Code == VerdictRecomposition {
			frac = 1 // weight flat by design
		}
		cs = append(cs, scored("outcome", "Rate of change", 15, frac,
			fmt.Sprintf("Losing %.2f %%/week (target %.2f–%.2f).", loss, lo, hi), 1, 2, 3))
	} else {
		drift := math.Abs(m.RatePctPerWeek)
		cs = append(cs, scored("outcome", "Weight stable", 15, linear(drift, 3*cfg.StableRatePct, cfg.StableRatePct),
			fmt.Sprintf("Changing %+.2f %%/week during %s (target within ±%.2f).", m.RatePctPerWeek, phaseName(phase), cfg.StableRatePct), 11, 13))
	}
	switch strengthDir(m, cfg) {
	case "unknown":
		cs = append(cs, noData("outcome", "Strength", 8, "Unknown: not enough logged sessions per exercise.", 8, 25))
	case "down":
		cs = append(cs, scored("outcome", "Strength", 8, linear(m.StrengthPctPerWeek, -3*cfg.StrengthFlatPct, -cfg.StrengthFlatPct),
			fmt.Sprintf("Dropping %+.1f %%/week.", m.StrengthPctPerWeek), 8, 25))
	default:
		cs = append(cs, scored("outcome", "Strength", 8, 1, fmt.Sprintf("%+.1f %%/week: holding or rising.", m.StrengthPctPerWeek), 8, 25))
	}
	compFrac := map[string]float64{
		VerdictFatLossLeanKept: 1, VerdictRecomposition: 1, VerdictLeanGain: 0.7, VerdictFatLossLikely: 0.6,
		VerdictWatchStrength: 0.4, VerdictUnclear: 0.3, VerdictNoDeficit: 0.2, VerdictLeanLossRisk: 0.1, VerdictFatGain: 0,
	}
	if f, ok := compFrac[v.Code]; ok && v.Code != VerdictInsufficient {
		cs = append(cs, scored("outcome", "Body composition", 7, f, v.Label+".", v.Refs...))
	} else {
		cs = append(cs, noData("outcome", "Body composition", 7, "Unknown: needs weight, strength and waist trends.", 28))
	}

	// ── Nutrition (25) ───────────────────────────────────────────────────────────
	if m.NutritionValid && m.TrendValid {
		pt := proteinTargetFor(m, phase, cfg)
		floor := cfg.ProteinFloorGPerKg * m.TrendWeightKg
		cs = append(cs, scored("nutrition", "Protein", 14, linear(m.AvgProteinG, floor, pt.MinG),
			fmt.Sprintf("%.0f g/day, %.1f g/kg (target ≥%.0f g). %s.", m.AvgProteinG, m.ProteinGPerKg, pt.MinG, pt.Why), 6, 29, 1, 34, 33))

		// Fat: 20–35 % of kcal (ACSM, IOM AMDR) and ≥0.5 g/kg. Below 20 % costs points fast
		// (chronic low fat lowers testosterone in men); above 35 % only a little, since at equal
		// calories the ratio barely changes fat loss.
		pctFrac := 1.0
		switch {
		case m.FatPctKcal < cfg.FatMinPctKcal:
			pctFrac = linear(m.FatPctKcal, cfg.FatMinPctKcal-10, cfg.FatMinPctKcal)
		case m.FatPctKcal > cfg.FatHighPctKcal:
			pctFrac = 1 - 0.5*linear(m.FatPctKcal, cfg.FatHighPctKcal, cfg.FatHighPctKcal+15)
		}
		fatFrac := math.Min(pctFrac, linear(m.FatGPerKg, cfg.FatMinGPerKg/2, cfg.FatMinGPerKg))
		cs = append(cs, scored("nutrition", "Dietary fat", 6, fatFrac,
			fmt.Sprintf("%.0f %% of kcal, %.2f g/kg (target %.0f–%.0f %% and ≥%.1f g/kg).", m.FatPctKcal, m.FatGPerKg, cfg.FatMinPctKcal, cfg.FatHighPctKcal, cfg.FatMinGPerKg), 31, 35, 37))

		// Carbs: in a fed state, carb intake doesn't change lifting performance for sessions up to
		// ~10 sets per muscle (Henselmans 2022), and carbs on top of enough protein don't raise
		// muscle protein synthesis. So ≥3 g/kg (ACSM) is only required when strength is dropping
		// or sessions exceed CarbsHighVolumeSets per muscle; otherwise only very low (ketogenic-
		// range) intake costs points.
		need, why := cfg.CarbsMinGPerKg, "no performance signal needs more"
		if strengthDir(m, cfg) == "down" {
			need, why = cfg.CarbsLowGPerKg, "strength is dropping"
		} else if v, mu := maxSetsPerSession(m); v > cfg.CarbsHighVolumeSets {
			need, why = cfg.CarbsLowGPerKg, fmt.Sprintf("%s gets ~%.0f sets per session", mu, v)
		}
		carbFrac := linear(m.CarbsGPerKg, need/3, need)
		cs = append(cs, scored("nutrition", "Carbs for training", 3, carbFrac,
			fmt.Sprintf("%.1f g/kg, %.0f %% of kcal (target ≥%.1f g/kg: %s).", m.CarbsGPerKg, m.CarbsPctKcal, need, why), 39, 31, 30))
	} else {
		cs = append(cs, noData("nutrition", "Protein", 14, "Unknown: not enough logged days.", 6))
		cs = append(cs, noData("nutrition", "Dietary fat", 6, "Unknown: not enough logged days.", 31))
		cs = append(cs, noData("nutrition", "Carbs for training", 3, "Unknown: not enough logged days.", 31))
	}
	if lim := cfg.LowIntakeKcalPerKgFFM[cfg.Sex]; m.FFMEstimateValid && m.KcalPerKgFFM > 0 {
		cs = append(cs, scored("nutrition", "Enough energy", 2, linear(m.KcalPerKgFFM, lim-10, lim),
			fmt.Sprintf("~%.0f kcal per kg fat-free mass before training (flag below %.0f; approximate).", m.KcalPerKgFFM, lim), 36, 31))
	} else {
		cs = append(cs, noData("nutrition", "Enough energy", 2, "Unknown: needs a body-fat trend and logged intake.", 36))
	}

	// ── Training (15) ────────────────────────────────────────────────────────────
	if m.AdherenceValid {
		cs = append(cs, scored("training", "Planned sessions", 10, linear(m.SessionAdherence, 0.25, 1),
			fmt.Sprintf("%.1f sessions/week, %.0f %% of plan.", m.SessionsPerWeek, m.SessionAdherence*100), 23))
	} else {
		cs = append(cs, noData("training", "Planned sessions", 10, "Unknown: no training plan or session data.", 23))
	}
	var trained, twice int
	var under []string
	for mu, f := range m.MuscleFrequencyWeek {
		if m.SetsPerMuscleWeek[mu]*float64(cfg.TrainingWindow)/7 < cfg.MinSetsForFreq {
			continue
		}
		trained++
		if f >= cfg.MinMuscleFreq {
			twice++
		} else {
			under = append(under, mu)
		}
	}
	if trained > 0 {
		sort.Strings(under)
		d := fmt.Sprintf("%d of %d trained muscle groups hit ≥%.0f×/week.", twice, trained, cfg.MinMuscleFreq)
		if len(under) > 0 {
			d += " Below: " + strings.Join(under, ", ") + "."
		}
		cs = append(cs, scored("training", "Muscle frequency", 5, float64(twice)/float64(trained), d, 22))
	} else {
		cs = append(cs, noData("training", "Muscle frequency", 5, "Unknown: no logged sets.", 22))
	}

	// ── Recovery (10) ────────────────────────────────────────────────────────────
	if m.CheckinCount > 0 {
		cs = append(cs, scored("recovery", "Sleep", 5, linear(float64(m.LowSleep), float64(cfg.RecentCheckins), 0),
			fmt.Sprintf("Poor on %d of the last %d check-ins.", m.LowSleep, min(cfg.RecentCheckins, m.CheckinCount)), 32, 20))
		cs = append(cs, scored("recovery", "Fatigue", 5, linear(float64(m.HighFatigue), float64(cfg.RecentCheckins), 0),
			fmt.Sprintf("High on %d of the last %d check-ins.", m.HighFatigue, min(cfg.RecentCheckins, m.CheckinCount)), 19, 20))
	} else {
		cs = append(cs, noData("recovery", "Sleep", 5, "Unknown: no check-ins.", 32))
		cs = append(cs, noData("recovery", "Fatigue", 5, "Unknown: no check-ins.", 19))
	}

	var earned, total, known float64
	for _, c := range cs {
		earned += c.Points
		total += c.Max
		if c.Status != CheckNoData {
			known += c.Max
		}
	}
	sc := Scorecard{Checks: cs, Score: int(math.Floor(100 * earned / total)), Coverage: known / total}
	sc.Grade, sc.Summary = grade(sc)
	return sc
}

// maxSetsPerSession is the highest weekly sets ÷ weekly frequency across muscle groups.
func maxSetsPerSession(m Metrics) (float64, string) {
	var best float64
	var name string
	for mu, sets := range m.SetsPerMuscleWeek {
		if f := m.MuscleFrequencyWeek[mu]; f > 0 && sets/f > best {
			best, name = sets/f, mu
		}
	}
	return best, name
}

func grade(s Scorecard) (string, string) {
	if s.Coverage < 0.6 {
		return "Not measurable", fmt.Sprintf("Only %.0f %% of the score is backed by data. Fix tracking first; the number below is mostly missing data, not a verdict.", s.Coverage*100)
	}
	switch {
	case s.Score >= 85:
		return "On track", "The fundamentals are in place. Don't change what's working."
	case s.Score >= 70:
		return "Mostly on track", "Solid base with gaps that will slow results. Close the biggest one first."
	case s.Score >= 50:
		return "Inconsistent", "Some things are working, but the gaps are big enough to stall progress."
	default:
		return "Off track", "The current approach isn't producing results. Fix the basics before anything else."
	}
}
