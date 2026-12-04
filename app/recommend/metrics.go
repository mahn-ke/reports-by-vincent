package recommend

import (
	"math"
	"sort"
	"time"
)

// Metrics are the numbers the rules look at. Every derived value has a Valid flag; rules never use an
// invalid value.
type Metrics struct {
	// Weight.
	WeighIns14     int     `json:"weigh_ins_14"`
	TrendWeightKg  float64 `json:"trend_weight_kg"`
	TrendValid     bool    `json:"trend_valid"`
	RatePctPerWeek float64 `json:"rate_pct_per_week"` // negative = losing
	LossPctPerWeek float64 `json:"loss_pct_per_week"` // positive = losing
	RateValid      bool    `json:"rate_valid"`

	// Body fat (BIA: tie-breaker only).
	BodyFatTrendPct     float64 `json:"body_fat_trend_pct"`
	LatestBodyFatPct    float64 `json:"latest_body_fat_pct"`
	BodyFatJumpPts      float64 `json:"body_fat_jump_pts"` // latest reading minus trend before it
	BodyFatSlopePerWeek float64 `json:"body_fat_slope_per_week"`
	BodyFatValid        bool    `json:"body_fat_valid"`
	FFMSlopeKgPerWeek   float64 `json:"ffm_slope_kg_per_week"`
	FFMValid            bool    `json:"ffm_valid"`

	// Strength.
	StrengthPctPerWeek float64 `json:"strength_pct_per_week"`
	StrengthExercises  int     `json:"strength_exercises"`
	StrengthValid      bool    `json:"strength_valid"`

	// Volume and frequency (last TrainingWindow days, per week).
	SetsPerMuscleWeek     map[string]float64 `json:"sets_per_muscle_week"`
	MuscleFrequencyWeek   map[string]float64 `json:"muscle_frequency_week"`
	SessionsPerWeek       float64            `json:"sessions_per_week"`
	SessionAdherence      float64            `json:"session_adherence"`
	AdherenceValid        bool               `json:"adherence_valid"`
	TrainingDataAvailable bool               `json:"training_data_available"`

	// Nutrition (last NutritionWindow days ending yesterday, averaged over logged days).
	LoggedDays     int     `json:"logged_days"`
	Completeness   float64 `json:"completeness"`
	AvgKcal        float64 `json:"avg_kcal"`
	AvgProteinG    float64 `json:"avg_protein_g"`
	AvgCarbsG      float64 `json:"avg_carbs_g"`
	AvgFatG        float64 `json:"avg_fat_g"`
	NutritionValid bool    `json:"nutrition_valid"`
	ProteinGPerKg  float64 `json:"protein_g_per_kg"`
	CarbsGPerKg    float64 `json:"carbs_g_per_kg"`
	FatGPerKg      float64 `json:"fat_g_per_kg"`
	FatPctKcal     float64 `json:"fat_pct_kcal"`
	ProteinPctKcal float64 `json:"protein_pct_kcal"`
	CarbsPctKcal   float64 `json:"carbs_pct_kcal"`
	// Protein per kg of estimated fat-free mass (trend weight × (1 − BIA body fat)); needs BodyFatValid.
	ProteinGPerKgFFM float64 `json:"protein_g_per_kg_ffm"`
	// Intake per kg fat-free mass. Not true energy availability (exercise expenditure is unknown),
	// but intake below the low-EA threshold means EA is certainly below it.
	KcalPerKgFFM     float64 `json:"kcal_per_kg_ffm"`
	FFMEstimateKg    float64 `json:"ffm_estimate_kg"`
	FFMEstimateValid bool    `json:"ffm_estimate_valid"`
	TDEE             float64 `json:"tdee"`
	TDEEValid        bool    `json:"tdee_valid"`

	// Wellness.
	CheckinCount     int      `json:"checkin_count"`
	Latest           *Checkin `json:"latest,omitempty"`
	HighFatigue      int      `json:"high_fatigue_recent"` // of the last RecentCheckins check-ins
	HighSoreness     int      `json:"high_soreness_recent"`
	HighHunger       int      `json:"high_hunger_recent"`
	LowSleep         int      `json:"low_sleep_recent"`
	HooperAvg7       float64  `json:"hooper_avg_7"` // fatigue + soreness + stress + (6 − sleep), 4–20
	HooperValid      bool     `json:"hooper_valid"`
	HighFatigueSpanD float64  `json:"high_fatigue_span_days"` // days between first and last high-fatigue check-in

	// Waist.
	WaistSlopeCmPerWeek float64 `json:"waist_slope_cm_per_week"`
	WaistValid          bool    `json:"waist_valid"`
	DaysSinceWaist      float64 `json:"days_since_waist"` // -1 = never measured

	// Phase.
	PhaseKnown        bool    `json:"phase_known"`
	WeeksInPhase      float64 `json:"weeks_in_phase"`
	WeeksInBlock      float64 `json:"weeks_in_block"`
	LossSinceBlockPct float64 `json:"loss_since_block_pct"`
	WeeksSinceDeload  float64 `json:"weeks_since_deload"` // -1 = unknown
}

const day = 24 * time.Hour

func dateKey(t time.Time, loc *time.Location) string { return t.In(loc).Format("2006-01-02") }

func parseDate(s string, loc *time.Location) (time.Time, bool) {
	t, err := time.ParseInLocation("2006-01-02", s, loc)
	return t, err == nil
}

func startOfDay(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, t.Location())
}

// linearSlope returns the least-squares slope of y over x. ok is false with fewer than 2 distinct x.
func linearSlope(x, y []float64) (slope float64, ok bool) {
	n := float64(len(x))
	if len(x) < 2 || len(x) != len(y) {
		return 0, false
	}
	var sx, sy float64
	for i := range x {
		sx += x[i]
		sy += y[i]
	}
	mx, my := sx/n, sy/n
	var num, den float64
	for i := range x {
		num += (x[i] - mx) * (y[i] - my)
		den += (x[i] - mx) * (x[i] - mx)
	}
	if den == 0 {
		return 0, false
	}
	return num / den, true
}

// epley returns the estimated one-rep max.
func epley(weightKg float64, reps int) float64 {
	if reps <= 0 || weightKg <= 0 {
		return 0
	}
	if reps == 1 {
		return weightKg
	}
	return weightKg * (1 + float64(reps)/30)
}

func median(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	s := append([]float64(nil), v...)
	sort.Float64s(s)
	m := len(s) / 2
	if len(s)%2 == 1 {
		return s[m]
	}
	return (s[m-1] + s[m]) / 2
}

func daysBetween(a, b time.Time) float64 { return b.Sub(a).Hours() / 24 }

// dailyBody collapses readings to one per local day (the first reading of the day: the morning one).
type dayValue struct {
	t time.Time // start of day
	v float64
}

func dailyFirst(points []BodyPoint, loc *time.Location, get func(BodyPoint) float64) []dayValue {
	sorted := append([]BodyPoint(nil), points...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].At.Before(sorted[j].At) })
	var out []dayValue
	seen := map[string]bool{}
	for _, p := range sorted {
		v := get(p)
		if v <= 0 {
			continue
		}
		k := dateKey(p.At, loc)
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, dayValue{t: startOfDay(p.At.In(loc)), v: v})
	}
	return out
}

func ewma(vals []dayValue, alpha float64) float64 {
	if len(vals) == 0 {
		return 0
	}
	trend := vals[0].v
	for _, d := range vals[1:] {
		trend += alpha * (d.v - trend)
	}
	return trend
}

func slopeSince(vals []dayValue, from time.Time) (slopePerDay float64, n int, spanDays float64, ok bool) {
	var x, y []float64
	var first, last time.Time
	for _, d := range vals {
		if d.t.Before(from) {
			continue
		}
		if len(x) == 0 {
			first = d.t
		}
		last = d.t
		x = append(x, daysBetween(from, d.t))
		y = append(y, d.v)
	}
	s, ok := linearSlope(x, y)
	return s, len(x), daysBetween(first, last), ok
}

// computeMetrics derives all metrics from the input.
func computeMetrics(in Input, cfg Config) Metrics {
	loc := in.Now.Location()
	today := startOfDay(in.Now)
	m := Metrics{DaysSinceWaist: -1, WeeksSinceDeload: -1}

	// Weight trend and rate. The trend is an EWMA of morning weights; the rate is a least-squares slope
	// over the raw daily weights in the window (a slope over the EWMA would lag by ~1/alpha days).
	weights := dailyFirst(in.Body, loc, func(p BodyPoint) float64 { return p.WeightKg })
	for _, d := range weights {
		if !d.t.Before(today.Add(-13 * day)) {
			m.WeighIns14++
		}
	}
	if len(weights) > 0 {
		m.TrendWeightKg = ewma(weights, cfg.EWMAAlpha)
		m.TrendValid = true
	}
	if s, n, span, ok := slopeSince(weights, today.Add(-time.Duration(cfg.RateWindowDays-1)*day)); ok &&
		m.WeighIns14 >= cfg.MinWeighIns14 && n >= cfg.MinWeighIns14 && span >= 10 && m.TrendWeightKg > 0 {
		m.RatePctPerWeek = s * 7 / m.TrendWeightKg * 100
		m.LossPctPerWeek = -m.RatePctPerWeek
		m.RateValid = true
	}

	// Body fat and fat-free mass (BIA).
	bf := dailyFirst(in.Body, loc, func(p BodyPoint) float64 { return p.BodyFatPct })
	if len(bf) > 0 {
		m.BodyFatTrendPct = ewma(bf, cfg.EWMAAlpha)
		m.LatestBodyFatPct = bf[len(bf)-1].v
		if len(bf) >= 2 {
			m.BodyFatJumpPts = m.LatestBodyFatPct - ewma(bf[:len(bf)-1], cfg.EWMAAlpha)
		}
	}
	bfFrom := today.Add(-time.Duration(cfg.BodyFatWindow-1) * day)
	if s, n, span, ok := slopeSince(bf, bfFrom); ok && n >= 4 && span >= 14 {
		m.BodyFatSlopePerWeek = s * 7
		m.BodyFatValid = true
	} else if len(bf) > 0 {
		m.BodyFatValid = false
	}
	ffm := dailyFirst(in.Body, loc, func(p BodyPoint) float64 {
		if p.WeightKg <= 0 || p.BodyFatPct <= 0 {
			return 0
		}
		return p.WeightKg * (1 - p.BodyFatPct/100)
	})
	if s, n, span, ok := slopeSince(ffm, bfFrom); ok && n >= 4 && span >= 14 {
		m.FFMSlopeKgPerWeek = s * 7
		m.FFMValid = true
	}

	computeStrength(&m, in, cfg, loc, today)
	computeTraining(&m, in, cfg, loc, today)
	computeNutrition(&m, in, cfg, loc, today, weights)
	computeWellness(&m, in, cfg, today)

	// Fat-free mass estimate for FFM-based protein and intake targets. BIA's absolute error is
	// several points, so this only refines targets; it never drives a verdict.
	if m.TrendValid && m.BodyFatTrendPct > 0 && len(bf) >= cfg.MinWeighIns14 {
		m.FFMEstimateKg = m.TrendWeightKg * (1 - m.BodyFatTrendPct/100)
		m.FFMEstimateValid = true
		if m.NutritionValid {
			m.ProteinGPerKgFFM = m.AvgProteinG / m.FFMEstimateKg
			m.KcalPerKgFFM = m.AvgKcal / m.FFMEstimateKg
		}
	}

	// Phase timing.
	if in.Phase.Kind != "" && !in.Phase.StartedAt.IsZero() {
		m.PhaseKnown = true
		m.WeeksInPhase = daysBetween(in.Phase.StartedAt, in.Now) / 7
		blockStart := in.Phase.BlockStartedAt
		if blockStart.IsZero() {
			blockStart = in.Phase.StartedAt
		}
		m.WeeksInBlock = daysBetween(blockStart, in.Now) / 7
	}
	if in.Phase.BlockStartWeightKg > 0 && m.TrendValid {
		m.LossSinceBlockPct = (in.Phase.BlockStartWeightKg - m.TrendWeightKg) / in.Phase.BlockStartWeightKg * 100
	}
	if !in.LastDeloadAt.IsZero() {
		m.WeeksSinceDeload = daysBetween(in.LastDeloadAt, in.Now) / 7
	}
	return m
}

func computeStrength(m *Metrics, in Input, cfg Config, loc *time.Location, today time.Time) {
	from := today.Add(-time.Duration(cfg.StrengthWindow-1) * day)
	// Top-set e1RM per exercise per date.
	top := map[int]map[string]float64{}
	for _, s := range in.Sets {
		if s.Timed || s.Reps > cfg.StrengthMaxReps {
			continue // holds have no e1RM
		}
		t, ok := parseDate(s.Date, loc)
		if !ok || t.Before(from) || t.After(today) {
			continue
		}
		e := epley(s.WeightKg, s.Reps)
		if e <= 0 {
			continue
		}
		if top[s.ExerciseID] == nil {
			top[s.ExerciseID] = map[string]float64{}
		}
		if e > top[s.ExerciseID][s.Date] {
			top[s.ExerciseID][s.Date] = e
		}
	}
	// Normalise each qualifying exercise to its own median, then bucket by week.
	weekly := map[int][]float64{}
	for _, byDate := range top {
		if len(byDate) < cfg.StrengthMinSess {
			continue
		}
		var vals []float64
		for _, v := range byDate {
			vals = append(vals, v)
		}
		med := median(vals)
		if med <= 0 {
			continue
		}
		m.StrengthExercises++
		for d, v := range byDate {
			t, _ := parseDate(d, loc)
			w := int(daysBetween(from, t) / 7)
			weekly[w] = append(weekly[w], v/med)
		}
	}
	if m.StrengthExercises < cfg.StrengthMinEx || len(weekly) < 3 {
		return
	}
	var x, y []float64
	for w, vals := range weekly {
		x = append(x, float64(w))
		y = append(y, median(vals))
	}
	if s, ok := linearSlope(x, y); ok {
		m.StrengthPctPerWeek = s * 100
		m.StrengthValid = true
	}
}

func computeTraining(m *Metrics, in Input, cfg Config, loc *time.Location, today time.Time) {
	from := today.Add(-time.Duration(cfg.TrainingWindow-1) * day)
	weeks := float64(cfg.TrainingWindow) / 7
	inWindow := func(d string) bool {
		t, ok := parseDate(d, loc)
		return ok && !t.Before(from) && !t.After(today)
	}
	m.SetsPerMuscleWeek = map[string]float64{}
	m.MuscleFrequencyWeek = map[string]float64{}
	muscleDates := map[string]map[string]bool{}
	sessions := map[string]bool{}
	for _, s := range in.Sets {
		if !inWindow(s.Date) {
			continue
		}
		sessions[s.Date] = true
		for _, mu := range s.Muscles {
			m.SetsPerMuscleWeek[mu] += 1 / weeks
			if muscleDates[mu] == nil {
				muscleDates[mu] = map[string]bool{}
			}
			muscleDates[mu][s.Date] = true
		}
	}
	for mu, ds := range muscleDates {
		m.MuscleFrequencyWeek[mu] = float64(len(ds)) / weeks
	}
	for _, d := range append(append([]string(nil), in.GymDays...), in.Sessions...) {
		if inWindow(d) {
			sessions[d] = true
		}
	}
	m.SessionsPerWeek = float64(len(sessions)) / weeks
	m.TrainingDataAvailable = len(in.Sets) > 0 || len(in.GymDays) > 0 || len(in.Sessions) > 0
	if in.PlannedSessionsPerWeek > 0 && m.TrainingDataAvailable {
		m.SessionAdherence = m.SessionsPerWeek / in.PlannedSessionsPerWeek
		m.AdherenceValid = true
	}
}

func computeNutrition(m *Metrics, in Input, cfg Config, loc *time.Location, today time.Time, weights []dayValue) {
	byDate := map[string]NutritionDay{}
	for _, n := range in.Nutrition {
		byDate[n.Date] = n
	}
	// Today is usually still being logged, so windows end yesterday.
	window := func(days int) (logged []NutritionDay) {
		for i := 1; i <= days; i++ {
			k := dateKey(today.Add(-time.Duration(i)*day), loc)
			if n, ok := byDate[k]; ok && n.Kcal >= cfg.MinLoggedKcal {
				logged = append(logged, n)
			}
		}
		return logged
	}
	logged := window(cfg.NutritionWindow)
	m.LoggedDays = len(logged)
	m.Completeness = float64(len(logged)) / float64(cfg.NutritionWindow)
	if len(logged) > 0 {
		for _, n := range logged {
			m.AvgKcal += n.Kcal
			m.AvgProteinG += n.ProteinG
			m.AvgCarbsG += n.CarbsG
			m.AvgFatG += n.FatG
		}
		k := float64(len(logged))
		m.AvgKcal /= k
		m.AvgProteinG /= k
		m.AvgCarbsG /= k
		m.AvgFatG /= k
		m.NutritionValid = true
		if m.TrendWeightKg > 0 {
			m.ProteinGPerKg = m.AvgProteinG / m.TrendWeightKg
			m.CarbsGPerKg = m.AvgCarbsG / m.TrendWeightKg
			m.FatGPerKg = m.AvgFatG / m.TrendWeightKg
		}
		if m.AvgKcal > 0 {
			m.FatPctKcal = m.AvgFatG * 9 / m.AvgKcal * 100
			m.ProteinPctKcal = m.AvgProteinG * 4 / m.AvgKcal * 100
			m.CarbsPctKcal = m.AvgCarbsG * 4 / m.AvgKcal * 100
		}
	}

	// Adaptive TDEE: intake minus the energy in the weight change over the same window.
	tLogged := window(cfg.TDEEWindowDays)
	if float64(len(tLogged))/float64(cfg.TDEEWindowDays) >= cfg.TDEECompleteness {
		from := today.Add(-time.Duration(cfg.TDEEWindowDays) * day)
		if s, n, span, ok := slopeSince(weights, from); ok && n >= cfg.MinWeighIns14 && span >= 14 {
			var kcal float64
			for _, d := range tLogged {
				kcal += d.Kcal
			}
			m.TDEE = kcal/float64(len(tLogged)) - s*cfg.KcalPerKg
			m.TDEEValid = true
		}
	}
}

func computeWellness(m *Metrics, in Input, cfg Config, today time.Time) {
	cs := append([]Checkin(nil), in.Checkins...)
	sort.Slice(cs, func(i, j int) bool { return cs[i].At.Before(cs[j].At) })
	// Only check-ins from the last 21 days count as "recent".
	var recent []Checkin
	for _, c := range cs {
		if daysBetween(c.At, in.Now) <= 21 {
			recent = append(recent, c)
		}
	}
	m.CheckinCount = len(cs)
	if len(recent) > 0 {
		l := recent[len(recent)-1]
		m.Latest = &l
	}
	if len(recent) > cfg.RecentCheckins {
		recent = recent[len(recent)-cfg.RecentCheckins:]
	}
	var firstHigh, lastHigh time.Time
	for _, c := range recent {
		if c.Fatigue >= cfg.HighScore {
			m.HighFatigue++
			if firstHigh.IsZero() {
				firstHigh = c.At
			}
			lastHigh = c.At
		}
		if c.Soreness >= cfg.HighScore {
			m.HighSoreness++
		}
		if c.Hunger >= cfg.HighScore {
			m.HighHunger++
		}
		if c.Sleep > 0 && c.Sleep <= cfg.LowSleepScore {
			m.LowSleep++
		}
	}
	if !firstHigh.IsZero() {
		m.HighFatigueSpanD = daysBetween(firstHigh, lastHigh)
	}
	var sum float64
	var n int
	for _, c := range cs {
		if daysBetween(c.At, in.Now) > 7 || c.Fatigue == 0 || c.Sleep == 0 || c.Soreness == 0 || c.Stress == 0 {
			continue
		}
		sum += float64(c.Fatigue + c.Soreness + c.Stress + (6 - c.Sleep))
		n++
	}
	if n > 0 {
		m.HooperAvg7 = sum / float64(n)
		m.HooperValid = true
	}

	// Waist.
	var x, y []float64
	var first, last time.Time
	for _, c := range cs {
		if c.WaistCm <= 0 {
			continue
		}
		last = c.At
		if daysBetween(c.At, in.Now) > float64(cfg.WaistWindowDays) {
			continue
		}
		if len(x) == 0 {
			first = c.At
		}
		x = append(x, daysBetween(today, c.At))
		y = append(y, c.WaistCm)
	}
	if !last.IsZero() {
		m.DaysSinceWaist = math.Max(0, daysBetween(last, in.Now))
	}
	if len(x) >= 3 && daysBetween(first, last) >= float64(cfg.WaistMinSpanDays) {
		if s, ok := linearSlope(x, y); ok {
			m.WaistSlopeCmPerWeek = s * 7
			m.WaistValid = true
		}
	}
}
