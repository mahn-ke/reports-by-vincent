package recommend

// Verdict codes.
const (
	VerdictInsufficient    = "insufficient_data"
	VerdictFatLossLeanKept = "fat_loss_lean_kept"
	VerdictFatLossLikely   = "fat_loss_likely"
	VerdictLeanLossRisk    = "lean_loss_risk"
	VerdictWatchStrength   = "watch_strength"
	VerdictRecomposition   = "recomposition"
	VerdictNoDeficit       = "no_deficit"
	VerdictLeanGain        = "lean_gain"
	VerdictFatGain         = "fat_gain"
	VerdictUnclear         = "unclear"
)

func strengthDir(m Metrics, cfg Config) string {
	switch {
	case !m.StrengthValid:
		return "unknown"
	case m.StrengthPctPerWeek > cfg.StrengthFlatPct:
		return "up"
	case m.StrengthPctPerWeek < -cfg.StrengthFlatPct:
		return "down"
	default:
		return "stable"
	}
}

// waistDir uses the waist trend and falls back to the BIA body-fat trend as a tie-breaker.
func waistDir(m Metrics, cfg Config) string {
	if m.WaistValid {
		switch {
		case m.WaistSlopeCmPerWeek < -cfg.WaistFlatCm:
			return "down"
		case m.WaistSlopeCmPerWeek > cfg.WaistFlatCm:
			return "up"
		default:
			return "flat"
		}
	}
	if m.BodyFatValid {
		switch {
		case m.BodyFatSlopePerWeek < -cfg.BodyFatFlatPts:
			return "down"
		case m.BodyFatSlopePerWeek > cfg.BodyFatFlatPts:
			return "up"
		default:
			return "flat"
		}
	}
	return "unknown"
}

func weightDir(m Metrics, band TargetBand, cfg Config) string {
	switch {
	case !m.RateValid:
		return "unknown"
	case m.RatePctPerWeek > cfg.WeightFlatPct:
		return "up"
	case m.LossPctPerWeek <= cfg.WeightFlatPct:
		return "flat"
	case m.LossPctPerWeek > band.MaxPctPerWeek || m.LossPctPerWeek > cfg.MaxSafeLossPct:
		return "down_fast"
	case m.LossPctPerWeek < band.MinPctPerWeek:
		return "down_slow"
	default:
		return "down_band"
	}
}

// classify reads weight trend × strength trend × waist trend (BIA body fat only breaks ties), because a
// consumer BIA scale alone is too noisy to tell fat loss from water or lean-mass loss.
func classify(m Metrics, band TargetBand, cfg Config) Verdict {
	v := Verdict{Weight: weightDir(m, band, cfg), Str: strengthDir(m, cfg), Waist: waistDir(m, cfg)}
	set := func(code, label string, refs ...int) Verdict {
		v.Code, v.Label, v.Refs = code, label, refs
		return v
	}
	strengthKept := v.Str == "up" || v.Str == "stable"
	switch {
	case v.Weight == "unknown":
		return set(VerdictInsufficient, "Not enough weigh-ins to read a trend yet", 16, 17)
	case v.Weight == "down_fast" && v.Str == "down":
		return set(VerdictLeanLossRisk, "Losing fast while strength drops: likely losing lean mass", 7, 8)
	case (v.Weight == "down_band" || v.Weight == "down_slow" || v.Weight == "down_fast") && v.Str == "down":
		return set(VerdictWatchStrength, "Losing weight, but strength is slipping", 8, 25)
	case (v.Weight == "down_band" || v.Weight == "down_slow") && strengthKept && v.Waist == "down":
		return set(VerdictFatLossLeanKept, "Losing fat while keeping lean mass", 1, 2)
	case (v.Weight == "down_band" || v.Weight == "down_slow" || v.Weight == "down_fast") && v.Waist != "up":
		return set(VerdictFatLossLikely, "Weight trending down; fat loss likely (add waist measurements to confirm)", 1, 27)
	case v.Weight == "flat" && v.Str == "up" && v.Waist == "down":
		return set(VerdictRecomposition, "Recomposition: weight steady, waist down, strength up", 28)
	case v.Weight == "flat" && (v.Waist == "flat" || v.Waist == "unknown"):
		return set(VerdictNoDeficit, "Weight and waist steady: not in a real deficit, or logging gaps", 5, 26)
	case v.Weight == "up" && v.Waist == "up":
		return set(VerdictFatGain, "Weight and waist rising: fat gain", 5)
	case v.Weight == "up" && v.Str == "up":
		return set(VerdictLeanGain, "Weight and strength rising: lean gain (fine only in maintenance or recomp)", 15, 28)
	}
	return set(VerdictUnclear, "Signals disagree; keep collecting data", 19)
}
