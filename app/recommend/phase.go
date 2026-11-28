package recommend

import (
	"fmt"
	"math"
)

// targetBand picks the weekly loss rate from the smoothed body-fat trend: faster while body fat is
// higher, slower as you get leaner, to protect lean mass (refs 1, 2, 3). A previous band is kept until
// body fat is more than BandHysteresis points past its boundary, so a noisy BIA reading can't flip it.
func targetBand(m Metrics, in Input, cfg Config) TargetBand {
	bands := cfg.Bands[cfg.Sex]
	if len(bands) == 0 || m.BodyFatTrendPct <= 0 {
		return TargetBand{
			Name:          "flat default",
			MinPctPerWeek: cfg.FlatRatePct - cfg.FlatTolerancePct,
			MaxPctPerWeek: cfg.FlatRatePct + cfg.FlatTolerancePct,
			Source:        "flat",
		}
	}
	bf := m.BodyFatTrendPct
	idx := len(bands)
	for i, b := range bands {
		if bf >= b.MinBodyFatPct {
			idx = i + 1
			break
		}
	}
	if p := in.PrevBand; p >= 1 && p <= len(bands) && p != idx {
		lower := bands[p-1].MinBodyFatPct
		upper := math.Inf(1)
		if p > 1 {
			upper = bands[p-2].MinBodyFatPct
		}
		if p == len(bands) {
			lower = math.Inf(-1)
		}
		if bf >= lower-cfg.BandHysteresis && bf < upper+cfg.BandHysteresis {
			idx = p
		}
	}
	b := bands[idx-1]
	return TargetBand{Band: idx, Name: b.Name, MinPctPerWeek: b.MinRatePct, MaxPctPerWeek: b.MaxRatePct, Source: "bodyfat"}
}

// phaseRules returns phase-transition suggestions (P1–P6). gates says which data is trustworthy.
func phaseRules(in Input, m Metrics, band TargetBand, v Verdict, cfg Config, g gates) (actions, info []Recommendation) {
	kind := in.Phase.Kind
	if kind == "" {
		kind = PhaseDeficit
	}
	fatigueCluster := m.HighFatigue >= cfg.ClusterCount
	hungerCluster := m.HighHunger >= cfg.ClusterCount
	wellnessOK := !fatigueCluster && m.LowSleep < cfg.ClusterCount
	leanest := len(cfg.Bands[cfg.Sex])

	switch kind {
	case PhaseDeficit:
		// P3: end the block.
		if m.PhaseKnown && (m.WeeksInBlock >= cfg.MaxBlockWeeks || (!g.weight && m.LossSinceBlockPct >= cfg.MaxBlockLossPct)) {
			weeks := math.Max(math.Round(m.WeeksInBlock), cfg.MinMaintenanceWeek)
			actions = append(actions, rec("P3", fmt.Sprintf(
				"%.0f weeks in this fat-loss block, %.1f %% body weight lost. Eat at maintenance for at least %.0f weeks before the next block.",
				m.WeeksInBlock, m.LossSinceBlockPct, weeks)))
		}
		// P1: diet break by time or by signals.
		strDown := !g.training && strengthDir(m, cfg) == "down"
		if m.PhaseKnown && m.WeeksInPhase >= cfg.DietBreakEvery {
			actions = append(actions, rec("P1", fmt.Sprintf(
				"%.0f weeks of continuous deficit. Take %.0f weeks at maintenance, then resume.", m.WeeksInPhase, cfg.DietBreakWeeks)))
		} else if fatigueCluster && hungerCluster && strDown {
			actions = append(actions, rec("P1",
				"Fatigue and hunger are high on most recent check-ins and strength is dropping. Take 1–2 weeks at maintenance."))
		}
		// P2: refeeds when hunger is the problem.
		if hungerCluster {
			actions = append(actions, rec("P2", fmt.Sprintf(
				"Hunger ≥%d on %d of your last check-ins. Try 1–2 days per week at maintenance calories, extra from carbs.",
				cfg.HighScore, m.HighHunger)))
		}
		// P5: leanest band reached (no need to keep cutting).
		if leanest > 0 && band.Source == "bodyfat" && band.Band == leanest {
			actions = append(actions, rec("P5", fmt.Sprintf(
				"Body-fat trend ~%.1f %% is in the leanest band. Switch to lean maintenance / recomposition instead of cutting further.",
				m.BodyFatTrendPct)))
		}
	case PhaseDietBreak:
		if m.PhaseKnown && m.WeeksInPhase >= cfg.DietBreakWeeks && wellnessOK {
			actions = append(actions, rec("P4", fmt.Sprintf(
				"Diet break done (%.0f weeks). Resume the deficit at your previous calories.", m.WeeksInPhase)))
		}
	case PhaseMaintenance:
		minWeeks := math.Max(in.Phase.PrevBlockWeeks, cfg.MinMaintenanceWeek)
		stable := !g.weight && math.Abs(m.RatePctPerWeek) <= cfg.StableRatePct
		if m.PhaseKnown && m.WeeksInPhase >= minWeeks && stable && wellnessOK {
			actions = append(actions, rec("P4", fmt.Sprintf(
				"%.0f weeks at maintenance with stable weight (%+.2f %%/week). You can start the next fat-loss block.",
				m.WeeksInPhase, noNegZero(m.RatePctPerWeek))))
		}
		if v.Code == VerdictRecomposition {
			actions = append(actions, rec("P5", "Waist is going down and strength up at stable weight: stay in recomposition rather than starting a new cut."))
		}
	}

	// P6: band moved leaner since last run.
	if in.PrevBand > 0 && band.Source == "bodyfat" && band.Band > in.PrevBand {
		info = append(info, rec("P6", fmt.Sprintf(
			"Body-fat trend moved into the %q band. Target rate is now %.2f–%.2f %%/week.",
			band.Name, band.MinPctPerWeek, band.MaxPctPerWeek)))
	}
	return actions, info
}

// noNegZero avoids printing "-0.00" for tiny negative values.
func noNegZero(v float64) float64 {
	if math.Abs(v) < 0.005 {
		return 0
	}
	return v
}
