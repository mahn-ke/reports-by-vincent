package recommend

// RateBand maps a body-fat range to a target weekly loss rate (% body weight).
// Bands are ordered from highest body fat (band 1) to leanest.
type RateBand struct {
	Name          string  `json:"name"`
	MinBodyFatPct float64 `json:"min_body_fat_pct"` // inclusive lower bound of this band
	MinRatePct    float64 `json:"min_rate_pct"`
	MaxRatePct    float64 `json:"max_rate_pct"`
}

// Config holds every threshold. The values are heuristics derived from the cited papers, not values
// the papers prescribe.
type Config struct {
	Sex string `json:"sex"` // "", "male", "female"; "" → flat target rate

	// Target rate.
	FlatRatePct      float64               `json:"flat_rate_pct"`      // used when Sex or body fat is unknown
	FlatTolerancePct float64               `json:"flat_tolerance_pct"` // band = flat ± tolerance
	Bands            map[string][]RateBand `json:"bands"`
	BandHysteresis   float64               `json:"band_hysteresis"` // body-fat points needed to cross a boundary
	MaxSafeLossPct   float64               `json:"max_safe_loss_pct"`

	// Trends.
	EWMAAlpha        float64 `json:"ewma_alpha"`
	RateWindowDays   int     `json:"rate_window_days"`
	MinWeighIns14    int     `json:"min_weigh_ins_14"`
	BodyFatWindow    int     `json:"body_fat_window_days"`
	BodyFatJumpPts   float64 `json:"body_fat_jump_pts"`
	WeightFlatPct    float64 `json:"weight_flat_pct"` // |rate| below this = "≈"
	StableRatePct    float64 `json:"stable_rate_pct"` // maintenance drift tolerance
	StrengthWindow   int     `json:"strength_window_days"`
	StrengthMaxReps  int     `json:"strength_max_reps"`
	StrengthFlatPct  float64 `json:"strength_flat_pct"` // |strength slope| below this = stable
	StrengthMinEx    int     `json:"strength_min_exercises"`
	StrengthMinSess  int     `json:"strength_min_sessions"`
	WaistWindowDays  int     `json:"waist_window_days"`
	WaistMinSpanDays int     `json:"waist_min_span_days"`
	WaistFlatCm      float64 `json:"waist_flat_cm_per_week"`
	BodyFatFlatPts   float64 `json:"body_fat_flat_pts_per_week"`
	WaistReminderDay int     `json:"waist_reminder_days"`

	// Nutrition.
	NutritionWindow  int     `json:"nutrition_window_days"`
	MinLoggedKcal    float64 `json:"min_logged_kcal"`
	MinCompleteness  float64 `json:"min_completeness"`
	TDEEWindowDays   int     `json:"tdee_window_days"`
	TDEECompleteness float64 `json:"tdee_completeness"`
	KcalPerKg        float64 `json:"kcal_per_kg"`
	CutStepMin       float64 `json:"cut_step_min"`
	CutStepMax       float64 `json:"cut_step_max"`
	AddStepMin       float64 `json:"add_step_min"`
	AddStepMax       float64 `json:"add_step_max"`
	ProteinMinGPerKg float64 `json:"protein_min_g_per_kg"`
	ProteinAimGPerKg float64 `json:"protein_aim_g_per_kg"`
	CarbsLowGPerKg   float64 `json:"carbs_low_g_per_kg"`
	CarbsHighGPerKg  float64 `json:"carbs_high_g_per_kg"`
	FatMinPctKcal    float64 `json:"fat_min_pct_kcal"`
	FatMinGPerKg     float64 `json:"fat_min_g_per_kg"`
	FatHighPctKcal   float64 `json:"fat_high_pct_kcal"`
	// Deficit protein target: 2.3–3.1 g/kg fat-free mass (Helms 2014, Aragon 2017); when FFM is
	// unknown, ProteinDeficitGPerKg of body weight (inside Hector & Phillips' 1.6–2.4 g/kg).
	ProteinDeficitGPerKgFFM float64 `json:"protein_deficit_g_per_kg_ffm"`
	ProteinDeficitGPerKg    float64 `json:"protein_deficit_g_per_kg"`
	ProteinFloorGPerKg      float64 `json:"protein_floor_g_per_kg"` // RDA: zero score here
	CarbsMinGPerKg          float64 `json:"carbs_min_g_per_kg"`     // below: ketogenic range, may cost lean mass
	CarbsHighVolumeSets     float64 `json:"carbs_high_volume_sets"` // sets per muscle per session above which carbs help
	// Intake per kg FFM below which energy availability is certainly low (exercise expenditure
	// would only lower it further). Mountjoy 2023: ~30 for women (debated), ~9–25 for men.
	LowIntakeKcalPerKgFFM map[string]float64 `json:"low_intake_kcal_per_kg_ffm"`

	// Phases.
	MinWeeksBeforeCut  float64 `json:"min_weeks_before_cut"`
	DietBreakEvery     float64 `json:"diet_break_every_weeks"`
	DietBreakWeeks     float64 `json:"diet_break_weeks"`
	MaxBlockWeeks      float64 `json:"max_block_weeks"`
	MaxBlockLossPct    float64 `json:"max_block_loss_pct"`
	MinMaintenanceWeek float64 `json:"min_maintenance_weeks"`

	// Training.
	MinSetsPerMuscle  float64 `json:"min_sets_per_muscle"`
	MinMuscleFreq     float64 `json:"min_muscle_frequency"`
	MinSetsForFreq    float64 `json:"min_sets_for_frequency"` // muscles with fewer sets in 14 days are ignored for T6
	DeloadEveryWeeks  float64 `json:"deload_every_weeks"`
	MinAdherence      float64 `json:"min_adherence"`
	TrainingWindow    int     `json:"training_window_days"`
	VolumeCutFraction float64 `json:"volume_cut_fraction"`

	// Wellness (1–5 scales).
	HighScore      int `json:"high_score"`      // fatigue/soreness/stress/hunger at or above = high
	LowSleepScore  int `json:"low_sleep_score"` // sleep at or below = poor
	RecentCheckins int `json:"recent_checkins"`
	ClusterCount   int `json:"cluster_count"` // high on at least this many of the recent check-ins

	// Output.
	MaxActions int `json:"max_actions"`
	HoldDays   int `json:"hold_days"`
}

// DefaultConfig returns the thresholds documented in the plan's recommendation catalogue.
func DefaultConfig() Config {
	return Config{
		FlatRatePct:      0.5,
		FlatTolerancePct: 0.15,
		Bands: map[string][]RateBand{
			"male": {
				{Name: "higher body fat", MinBodyFatPct: 20, MinRatePct: 0.7, MaxRatePct: 1.0},
				{Name: "moderate body fat", MinBodyFatPct: 15, MinRatePct: 0.5, MaxRatePct: 0.75},
				{Name: "lean", MinBodyFatPct: 12, MinRatePct: 0.4, MaxRatePct: 0.6},
				{Name: "very lean", MinBodyFatPct: 0, MinRatePct: 0.25, MaxRatePct: 0.5},
			},
			"female": {
				{Name: "higher body fat", MinBodyFatPct: 28, MinRatePct: 0.7, MaxRatePct: 1.0},
				{Name: "moderate body fat", MinBodyFatPct: 23, MinRatePct: 0.5, MaxRatePct: 0.75},
				{Name: "lean", MinBodyFatPct: 20, MinRatePct: 0.4, MaxRatePct: 0.6},
				{Name: "very lean", MinBodyFatPct: 0, MinRatePct: 0.25, MaxRatePct: 0.5},
			},
		},
		BandHysteresis: 0.5,
		MaxSafeLossPct: 1.0,

		EWMAAlpha:        0.1,
		RateWindowDays:   21,
		MinWeighIns14:    4,
		BodyFatWindow:    28,
		BodyFatJumpPts:   1.5,
		WeightFlatPct:    0.2,
		StableRatePct:    0.25,
		StrengthWindow:   56,
		StrengthMaxReps:  12,
		StrengthFlatPct:  0.5,
		StrengthMinEx:    3,
		StrengthMinSess:  3,
		WaistWindowDays:  56,
		WaistMinSpanDays: 21,
		WaistFlatCm:      0.1,
		BodyFatFlatPts:   0.1,
		WaistReminderDay: 21,

		NutritionWindow:  14,
		MinLoggedKcal:    800,
		MinCompleteness:  0.7,
		TDEEWindowDays:   21,
		TDEECompleteness: 0.8,
		KcalPerKg:        7700,
		CutStepMin:       150,
		CutStepMax:       250,
		AddStepMin:       100,
		AddStepMax:       200,
		ProteinMinGPerKg: 1.6,
		ProteinAimGPerKg: 2.0,
		CarbsLowGPerKg:   3,
		CarbsHighGPerKg:  5,
		FatMinPctKcal:    20,
		FatMinGPerKg:     0.5,
		FatHighPctKcal:   35,

		ProteinDeficitGPerKgFFM: 2.3,
		ProteinDeficitGPerKg:    1.8,
		ProteinFloorGPerKg:      0.8,
		CarbsMinGPerKg:          1.5,
		CarbsHighVolumeSets:     10,
		LowIntakeKcalPerKgFFM:   map[string]float64{"female": 30, "male": 25, "": 25},

		MinWeeksBeforeCut:  2,
		DietBreakEvery:     7,
		DietBreakWeeks:     2,
		MaxBlockWeeks:      12,
		MaxBlockLossPct:    8,
		MinMaintenanceWeek: 4,

		MinSetsPerMuscle:  10,
		MinMuscleFreq:     2,
		MinSetsForFreq:    6,
		DeloadEveryWeeks:  8,
		MinAdherence:      0.75,
		TrainingWindow:    14,
		VolumeCutFraction: 1.0 / 3,

		HighScore:      4,
		LowSleepScore:  2,
		RecentCheckins: 3,
		ClusterCount:   2,

		MaxActions: 2,
		HoldDays:   14,
	}
}
