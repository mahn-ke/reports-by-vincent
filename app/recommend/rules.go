package recommend

import (
	"fmt"
	"math"
	"sort"
	"strings"
)

// CatalogueEntry is the fixed part of a recommendation; rules add the numbers.
type CatalogueEntry struct {
	ID       string `json:"id"`
	Category string `json:"category"`
	Lever    string `json:"lever"`
	Title    string `json:"title"`
	Refs     []int  `json:"refs"`
}

// Catalogue is every recommendation the engine can give, in tier order:
// data → recovery → phase → energy → macros → training.
var Catalogue = []CatalogueEntry{
	{"D1", "data", "data", "Reconnect a data source", nil},
	{"D2", "data", "logging", "Log food more consistently before changing anything", []int{26, 5}},
	{"D3", "data", "weighing", "Weigh more often, under the same conditions", []int{16, 17}},
	{"D4", "data", "", "Ignore today's body-fat jump (hydration artefact)", []int{16, 17}},
	{"D5", "data", "", "Measure your waist every 1–2 weeks", []int{27, 17}},

	{"R3", "recovery", "recovery", "High stress and fatigue: hold the deficit or take a break", []int{19, 9}},
	{"R1", "recovery", "sleep", "Prioritise sleep (7–9 h)", []int{32, 20}},
	{"R2", "recovery", "", "One rough check-in: watch, don't change", []int{19, 20}},

	{"P3", "phase", "phase", "End the block and start a maintenance phase", []int{11, 13, 14, 15}},
	{"P1", "phase", "phase", "Take a 1–2-week diet break at maintenance", []int{9, 10, 12}},
	{"P4", "phase", "phase", "Start the next deficit block", []int{11, 13}},
	{"P5", "phase", "phase", "Switch to recomposition / lean maintenance", []int{28, 15}},
	{"P2", "phase", "phase", "Optional: 1–2 maintenance-calorie refeed days per week", []int{18, 10}},
	{"P6", "phase", "", "Target rate slowed: body fat entered a leaner band", []int{1, 2, 3}},

	{"E2", "energy", "calories", "Eat a bit more", []int{2, 1, 7}},
	{"E1", "energy", "calories", "Eat a bit less", []int{1, 5}},
	{"E4", "energy", "", "Don't cut further: you're recomposing", []int{28, 8}},
	{"E3", "energy", "", "Keep calories as they are", []int{1, 2}},
	{"E5", "energy", "", "Eat at maintenance", []int{10, 12}},

	{"E6", "energy", "", "Intake is very low for your fat-free mass", []int{36, 31}},

	{"M1", "macros", "protein", "Eat more protein", []int{6, 29, 1, 34, 7}},
	{"M6", "macros", "fat", "Keep dietary fat at a healthy minimum", []int{31, 35, 37}},
	{"M4", "macros", "carbs", "Eat more carbs, around training", []int{39, 31, 1}},
	{"M2", "macros", "", "Protein on target", []int{6, 29, 34}},
	{"M3", "macros", "", "Take the cut from carbs or fat, never protein", []int{1, 30}},
	{"M5", "macros", "", "Where to cut: carbs or fat, whichever is higher", []int{30, 31}},

	{"T5", "training", "volume", "Take a deload week", []int{21}},
	{"T4", "training", "volume", "Cut volume by about a third, keep the loads", []int{24, 25}},
	{"T7", "training", "frequency", "Add a rest day", []int{24, 21}},
	{"T8", "training", "consistency", "Get back to your planned sessions", []int{23}},
	{"T6", "training", "frequency", "Train each muscle at least twice a week", []int{22}},
	{"T3", "training", "volume", "Add 1–2 sets per muscle group per week", []int{23}},
	{"T1", "training", "", "Keep progressive overload going", []int{23, 38}},
	{"T2", "training", "", "Hold loads rather than chase PRs during the deficit", []int{8, 25}},
}

var catalogueByID = func() map[string]CatalogueEntry {
	out := map[string]CatalogueEntry{}
	for _, e := range Catalogue {
		out[e.ID] = e
	}
	return out
}()

var tierOrder = func() map[string]int {
	out := map[string]int{}
	for i, e := range Catalogue {
		out[e.ID] = i
	}
	return out
}()

func rec(id, detail string) Recommendation {
	e := catalogueByID[id]
	return Recommendation{ID: id, Category: e.Category, Lever: e.Lever, Title: e.Title, Detail: detail, Refs: e.Refs}
}

// gates mark data that must not drive decisions (true = untrusted).
type gates struct {
	weight, nutrition, training bool
}

func roundTo(v, step float64) float64 { return math.Round(v/step) * step }

func clamp(v, lo, hi float64) float64 { return math.Max(lo, math.Min(hi, v)) }

func kcalStr(v float64) string {
	n := int(math.Round(v))
	s := fmt.Sprintf("%d", n)
	if n >= 1000 {
		s = fmt.Sprintf("%d,%03d", n/1000, n%1000)
	}
	return s
}

// Evaluate runs all rules and returns at most cfg.MaxActions actions, one per lever, skipping held levers.
func Evaluate(in Input, cfg Config) Result {
	m := computeMetrics(in, cfg)
	band := targetBand(m, in, cfg)
	v := classify(m, band, cfg)
	phase := in.Phase.Kind
	if phase == "" {
		phase = PhaseDeficit
	}
	res := Result{EngineVersion: EngineVersion, Metrics: m, Verdict: v, TargetBand: band, Phase: phase}

	var actions []Recommendation
	add := func(r Recommendation) {
		switch {
		case r.Lever == "":
			if r.ID == "E3" || r.ID == "E4" || r.ID == "E5" || r.ID == "M2" || r.ID == "T1" {
				res.Keep = append(res.Keep, r)
			} else {
				res.Info = append(res.Info, r)
			}
		default:
			actions = append(actions, r)
		}
	}

	// ── Data quality ────────────────────────────────────────────────────────────
	var g gates
	if len(in.SourceIssues) > 0 {
		var names []string
		for _, s := range in.SourceIssues {
			names = append(names, s.Source)
			switch s.Source {
			case "garmin":
				g.weight = true
			case "myfitnesspal":
				g.nutrition = true
			case "wger", "fitx":
				g.training = true
			}
		}
		r := rec("D1", fmt.Sprintf("%s needs you (%s). Until it's fixed, recommendations that depend on it are paused.",
			strings.Join(names, ", "), in.SourceIssues[0].Reason))
		r.Link = "/fix/" + in.SourceIssues[0].Source
		add(r)
	}
	if m.Completeness < cfg.MinCompleteness {
		g.nutrition = true
		add(rec("D2", fmt.Sprintf("Only %d of the last %d days are logged (need ≥%.0f %%). Calorie and macro advice is paused until logging is consistent.",
			m.LoggedDays, cfg.NutritionWindow, cfg.MinCompleteness*100)))
	}
	if !m.RateValid {
		g.weight = true
		add(rec("D3", fmt.Sprintf("%d weigh-ins in the last 14 days (need ≥%d). Weigh in the morning, after the toilet, before food and drink.",
			m.WeighIns14, cfg.MinWeighIns14)))
	}
	if m.LatestBodyFatPct > 0 && math.Abs(m.BodyFatJumpPts) > cfg.BodyFatJumpPts {
		add(rec("D4", fmt.Sprintf("Today's body-fat reading is %+.1f points off the trend. BIA swings with hydration; only the multi-week trend counts.",
			m.BodyFatJumpPts)))
	}
	if m.DaysSinceWaist < 0 || m.DaysSinceWaist > float64(cfg.WaistReminderDay) {
		msg := "No waist measurement yet."
		if m.DaysSinceWaist >= 0 {
			msg = fmt.Sprintf("Last waist measurement was %.0f days ago.", m.DaysSinceWaist)
		}
		add(rec("D5", msg+" Add it to the check-in every 1–2 weeks (at the navel, relaxed exhale); it's a better fat signal than the scale's body-fat %."))
	}

	// ── Recovery ────────────────────────────────────────────────────────────────
	fatigueCluster := m.HighFatigue >= cfg.ClusterCount
	recoveryFlag := false
	if l := m.Latest; l != nil && l.Stress >= cfg.HighScore && l.Fatigue >= cfg.HighScore {
		recoveryFlag = true
		add(rec("R3", fmt.Sprintf("Stress %d/5 and fatigue %d/5. Don't cut calories further right now; if it lasts, take a diet break.", l.Stress, l.Fatigue)))
	}
	if m.LowSleep >= cfg.ClusterCount {
		recoveryFlag = true
		add(rec("R1", fmt.Sprintf("Sleep was poor on %d of your last check-ins. Aim for 7–9 h; short sleep shifts weight loss toward lean mass.", m.LowSleep)))
	}
	if l := m.Latest; l != nil && l.Fatigue >= cfg.HighScore && m.HighFatigue == 1 && l.Stress < cfg.HighScore {
		add(rec("R2", "One high-fatigue check-in on its own isn't a trend. No change; see how the next ones look."))
	}
	if fatigueCluster {
		recoveryFlag = true
	}

	// ── Phase ───────────────────────────────────────────────────────────────────
	pActions, pInfo := phaseRules(in, m, band, v, cfg, g)
	for _, r := range pActions {
		add(r)
	}
	for _, r := range pInfo {
		add(r)
	}
	phaseChange := false
	for _, r := range pActions {
		if r.ID == "P1" || r.ID == "P3" || r.ID == "P4" {
			phaseChange = true
		}
	}

	// ── Energy ──────────────────────────────────────────────────────────────────
	strDir := strengthDir(m, cfg)
	if g.training {
		strDir = "unknown"
	}
	cutApplies := false
	lowIntake := m.FFMEstimateValid && m.KcalPerKgFFM > 0 && m.KcalPerKgFFM < cfg.LowIntakeKcalPerKgFFM[cfg.Sex]
	if !g.weight && !phaseChange {
		w := m.TrendWeightKg
		kcalFor := func(pctPerWeek float64) float64 { return pctPerWeek / 100 * w * cfg.KcalPerKg / 7 }
		target := func(delta float64) string {
			if m.NutritionValid && !g.nutrition {
				return fmt.Sprintf(" → ~%s kcal/day", kcalStr(roundTo(m.AvgKcal+delta, 50)))
			}
			return ""
		}
		switch phase {
		case PhaseDeficit, PhaseRecomp:
			mid := (band.MinPctPerWeek + band.MaxPctPerWeek) / 2
			loss := m.LossPctPerWeek
			switch {
			case loss > cfg.MaxSafeLossPct || (loss > band.MaxPctPerWeek && strDir == "down"):
				step := roundTo(clamp(kcalFor(loss-mid), cfg.AddStepMin, cfg.AddStepMax), 50)
				add(rec("E2", fmt.Sprintf("Losing %.2f %%/week (target %.2f–%.2f). Eat %s kcal/day more%s.",
					loss, band.MinPctPerWeek, band.MaxPctPerWeek, kcalStr(step), target(step))))
			case v.Code == VerdictRecomposition:
				add(rec("E4", "Weight is steady but waist is down and strength up. Keep calories; cutting harder would cost the muscle you're building."))
			case loss < band.MinPctPerWeek:
				weeksOK := !m.PhaseKnown || m.WeeksInPhase >= cfg.MinWeeksBeforeCut
				if phase == PhaseDeficit && weeksOK && !g.nutrition && !recoveryFlag && !lowIntake {
					step := roundTo(clamp(kcalFor(mid-loss), cfg.CutStepMin, cfg.CutStepMax), 50)
					add(rec("E1", fmt.Sprintf("Losing %.2f %%/week over 3 weeks (target %.2f–%.2f). Eat %s kcal/day less%s.",
						loss, band.MinPctPerWeek, band.MaxPctPerWeek, kcalStr(step), target(-step))))
					cutApplies = true
				}
			case strDir != "down":
				where := "inside"
				if loss > band.MaxPctPerWeek {
					where = "a little above"
				}
				add(rec("E3", fmt.Sprintf("Losing %.2f %%/week, %s the %.2f–%.2f target band, with strength holding.",
					loss, where, band.MinPctPerWeek, band.MaxPctPerWeek)))
			}
		case PhaseDietBreak, PhaseMaintenance:
			maint := "your current intake while weight is stable"
			if m.TDEEValid {
				maint = fmt.Sprintf("~%s kcal/day (your measured maintenance)", kcalStr(roundTo(m.TDEE, 50)))
			}
			switch {
			case m.RatePctPerWeek > cfg.StableRatePct && !g.nutrition:
				step := roundTo(clamp(kcalFor(m.RatePctPerWeek), cfg.CutStepMin, cfg.CutStepMax), 50)
				add(rec("E1", fmt.Sprintf("Gaining %.2f %%/week during %s. Trim %s kcal/day to get back to maintenance%s.",
					m.RatePctPerWeek, phaseName(phase), kcalStr(step), target(-step))))
				cutApplies = true
			case m.LossPctPerWeek > cfg.StableRatePct:
				step := roundTo(clamp(kcalFor(m.LossPctPerWeek), cfg.AddStepMin, cfg.AddStepMax), 50)
				add(rec("E2", fmt.Sprintf("Still losing %.2f %%/week during %s. Eat %s kcal/day more%s.",
					m.LossPctPerWeek, phaseName(phase), kcalStr(step), target(step))))
			default:
				add(rec("E5", "Eat at "+maint+"."))
			}
		}
	}
	if phaseChange {
		maint := "maintenance"
		if m.TDEEValid {
			maint = fmt.Sprintf("maintenance, ~%s kcal/day", kcalStr(roundTo(m.TDEE, 50)))
		}
		add(rec("E5", "With the phase change, eat at "+maint+"."))
	}

	// ── Macros ──────────────────────────────────────────────────────────────────
	if !g.nutrition && m.NutritionValid && m.TrendValid {
		w := m.TrendWeightKg
		pt := proteinTargetFor(m, phase, cfg)
		if m.AvgProteinG < pt.MinG {
			add(rec("M1", fmt.Sprintf("Protein averages %.0f g (%.1f g/kg). %s: at least %.0f g/day (+%.0f g).",
				m.AvgProteinG, m.ProteinGPerKg, pt.Why, roundTo(pt.MinG, 5), math.Max(0, roundTo(pt.MinG, 5)-m.AvgProteinG))))
		} else {
			add(rec("M2", fmt.Sprintf("Protein averages %.0f g (%.1f g/kg); target ≥%.0f g. %s.", m.AvgProteinG, m.ProteinGPerKg, pt.MinG, pt.Why)))
		}
		if lim := cfg.LowIntakeKcalPerKgFFM[cfg.Sex]; lowIntake {
			add(rec("E6", fmt.Sprintf("You eat ~%.0f kcal per kg of estimated fat-free mass; after training, energy availability is lower still. Below ~%.0f, hormones, bone and training suffer. Don't cut further. (Approximate: BIA-based.)",
				m.KcalPerKgFFM, lim)))
		}
		if m.FatPctKcal < cfg.FatMinPctKcal || m.FatGPerKg < cfg.FatMinGPerKg {
			aim := math.Max(cfg.FatMinGPerKg*w, cfg.FatMinPctKcal/100*m.AvgKcal/9)
			add(rec("M6", fmt.Sprintf("Fat averages %.0f g (%.0f %% of kcal, %.2f g/kg). Keep it at ≥ ~%.0f g/day.",
				m.AvgFatG, m.FatPctKcal, m.FatGPerKg, roundTo(aim, 5))))
		}
		if (strDir == "down" || fatigueCluster) && m.CarbsGPerKg < cfg.CarbsLowGPerKg {
			aim := roundTo(cfg.CarbsLowGPerKg*w, 10)
			add(rec("M4", fmt.Sprintf("Carbs average %.0f g (%.1f g/kg) while performance or energy is dropping. Move toward ~%.0f g/day, mostly before and after training; keep calories the same by trading fat.",
				m.AvgCarbsG, m.CarbsGPerKg, aim)))
		}
		if cutApplies {
			add(rec("M3", fmt.Sprintf("Keep protein at ≥%.0f g/day while cutting; take the reduction from carbs or fat.", cfg.ProteinMinGPerKg*w)))
			if m.CarbsGPerKg > cfg.CarbsHighGPerKg || m.FatPctKcal > cfg.FatHighPctKcal {
				carbExcess := m.CarbsGPerKg / cfg.CarbsHighGPerKg
				fatExcess := m.FatPctKcal / cfg.FatHighPctKcal
				which := fmt.Sprintf("carbs (%.1f g/kg is above what your training needs)", m.CarbsGPerKg)
				if fatExcess > carbExcess {
					which = fmt.Sprintf("fat (%.0f %% of kcal)", m.FatPctKcal)
				}
				add(rec("M5", "Take it from "+which+". The carb/fat split itself barely changes fat loss; total calories and protein do."))
			}
		}
	}

	// ── Training ────────────────────────────────────────────────────────────────
	if !g.training && m.TrainingDataAvailable {
		wellnessGood := !fatigueCluster && (m.Latest == nil || m.Latest.Fatigue < cfg.HighScore)
		sorenessCluster := m.HighSoreness >= cfg.ClusterCount
		switch {
		case fatigueCluster && sorenessCluster && strDir == "down" && m.HighFatigueSpanD >= 7:
			add(rec("T5", "Fatigue and soreness have been high for over a week while strength drops. Take a deload: ~50 % of your sets, same loads, for one week."))
		case m.WeeksSinceDeload >= cfg.DeloadEveryWeeks:
			add(rec("T5", fmt.Sprintf("%.0f weeks since your last deload. Plan one: ~50 %% of your sets, same loads, for one week.", m.WeeksSinceDeload)))
		}
		if fatigueCluster && strDir == "down" {
			add(rec("T4", fmt.Sprintf("Fatigue ≥%d on %d of your last check-ins and strength is dropping. Drop about a third of your sets (%s), keep the weights.",
				cfg.HighScore, m.HighFatigue, volumeSummary(m.SetsPerMuscleWeek, 1-cfg.VolumeCutFraction))))
		}
		if m.AdherenceValid && m.SessionsPerWeek > in.PlannedSessionsPerWeek && fatigueCluster {
			add(rec("T7", fmt.Sprintf("%.1f sessions/week against a plan of %.0f, with high fatigue. Add a rest day.",
				m.SessionsPerWeek, in.PlannedSessionsPerWeek)))
		}
		if m.AdherenceValid && m.SessionAdherence < cfg.MinAdherence {
			add(rec("T8", fmt.Sprintf("%.1f sessions/week over the last 2 weeks against a plan of %.0f. Consistency beats any other training change.",
				m.SessionsPerWeek, in.PlannedSessionsPerWeek)))
		}
		if wellnessGood {
			var lowFreq []string
			for mu, f := range m.MuscleFrequencyWeek {
				if !relevantMuscle(mu, m, in, cfg) {
					continue
				}
				if f < cfg.MinMuscleFreq {
					lowFreq = append(lowFreq, mu)
				}
			}
			if len(lowFreq) > 0 {
				sort.Strings(lowFreq)
				add(rec("T6", fmt.Sprintf("Trained less than twice a week: %s. Spread their sets over two sessions.", strings.Join(lowFreq, ", "))))
			}
		}
		if wellnessGood && strDir == "up" {
			var low []string
			for mu, s := range m.SetsPerMuscleWeek {
				if s < cfg.MinSetsPerMuscle {
					low = append(low, fmt.Sprintf("%s (%.0f)", mu, s))
				}
			}
			if len(low) > 0 {
				sort.Strings(low)
				add(rec("T3", fmt.Sprintf("Below %.0f sets/week: %s. Recovery is good and strength is rising, so add 1–2 sets for these.",
					cfg.MinSetsPerMuscle, strings.Join(low, ", "))))
			}
		}
		if strDir == "up" && wellnessGood {
			add(rec("T1", fmt.Sprintf("Strength index %+.1f %%/week. Keep adding reps first, then load.", m.StrengthPctPerWeek)))
		}
		if phase == PhaseDeficit && strDir == "stable" {
			add(rec("T2", fmt.Sprintf("Strength is flat (%+.1f %%/week). In a deficit that's a win: hold your loads.", m.StrengthPctPerWeek)))
		}
	}

	// ── Select actions: tier order, one per lever, skip held levers, at most MaxActions ──
	sort.SliceStable(actions, func(i, j int) bool { return tierOrder[actions[i].ID] < tierOrder[actions[j].ID] })
	held := map[string]bool{}
	for _, h := range in.Holds {
		if h.Until.After(in.Now) {
			held[h.Lever] = true
		}
	}
	used := map[string]bool{}
	for _, a := range actions {
		switch {
		case held[a.Lever] || used[a.Lever]:
			continue
		case len(res.Actions) < cfg.MaxActions:
			res.Actions = append(res.Actions, a)
			used[a.Lever] = true
		default:
			res.Deferred = append(res.Deferred, a)
			used[a.Lever] = true
		}
	}
	return res
}

// ProteinTarget is the daily protein the engine aims for in the current phase.
type ProteinTarget struct {
	MinG float64 // full credit at or above
	Why  string
}

// proteinTargetFor: in a deficit 2.3 g/kg fat-free mass (Helms 2014, Aragon 2017) when an FFM
// estimate exists, else 1.8 g/kg body weight (Hector & Phillips 1.6–2.4); otherwise 1.6 g/kg
// (Morton 2018 plateau).
func proteinTargetFor(m Metrics, phase string, cfg Config) ProteinTarget {
	if phase == PhaseDeficit {
		if m.FFMEstimateValid {
			return ProteinTarget{cfg.ProteinDeficitGPerKgFFM * m.FFMEstimateKg,
				fmt.Sprintf("In a deficit, aim for 2.3–3.1 g/kg of fat-free mass (~%.0f kg)", m.FFMEstimateKg)}
		}
		return ProteinTarget{cfg.ProteinDeficitGPerKg * m.TrendWeightKg, "In a deficit, aim for 1.8–2.4 g/kg body weight"}
	}
	return ProteinTarget{cfg.ProteinMinGPerKg * m.TrendWeightKg, "Aim for 1.6–2.2 g/kg body weight"}
}

func phaseName(p string) string {
	if p == PhaseDietBreak {
		return "the diet break"
	}
	return "maintenance"
}

// relevantMuscle limits T6 to planned muscles, or to muscles with real volume when there's no plan.
func relevantMuscle(mu string, m Metrics, in Input, cfg Config) bool {
	if len(in.PlannedSetsPerMuscle) > 0 {
		_, ok := in.PlannedSetsPerMuscle[mu]
		return ok
	}
	return m.SetsPerMuscleWeek[mu]*float64(cfg.TrainingWindow)/7 >= cfg.MinSetsForFreq
}

func volumeSummary(sets map[string]float64, factor float64) string {
	var total float64
	for _, s := range sets {
		total += s
	}
	if total == 0 {
		return "all muscle groups"
	}
	return fmt.Sprintf("~%.0f → ~%.0f sets/week in total", total, total*factor)
}
