// Package recommend turns body, nutrition, training and check-in data into at most two concrete,
// evidence-referenced changes. It is pure: no IO, no clock (Input.Now is the clock), so every rule
// is table-testable with synthetic data.
package recommend

import "time"

// EngineVersion is stored with every recommendation run so old runs stay explainable after rule changes.
const EngineVersion = "1.0.0"

// Phase kinds.
const (
	PhaseDeficit     = "deficit"
	PhaseDietBreak   = "diet_break"
	PhaseMaintenance = "maintenance"
	PhaseRecomp      = "recomp"
)

// BodyPoint is one scale reading. Zero values mean "not measured" (Garmin stores missing values as 0).
type BodyPoint struct {
	At         time.Time `json:"at"`
	WeightKg   float64   `json:"weight_kg"`
	BodyFatPct float64   `json:"body_fat_pct"`
	MuscleKg   float64   `json:"muscle_kg"`
}

// NutritionDay is one day of logged intake. Date is "2006-01-02".
type NutritionDay struct {
	Date     string  `json:"date"`
	Kcal     float64 `json:"kcal"`
	ProteinG float64 `json:"protein_g"`
	CarbsG   float64 `json:"carbs_g"`
	FatG     float64 `json:"fat_g"`
}

// SetEntry is one logged working set. Date is "2006-01-02".
type SetEntry struct {
	Date       string   `json:"date"`
	ExerciseID int      `json:"exercise_id"`
	WeightKg   float64  `json:"weight_kg"`
	Reps       int      `json:"reps"` // seconds for Timed sets
	Timed      bool     `json:"timed,omitempty"`
	Muscles    []string `json:"muscles"`
}

// Checkin is the post-weigh-in wellness check-in. All scores are 1–5.
// Fatigue, Soreness, Stress and Hunger: 5 = worst (very tired / very sore / very stressed / very hungry).
// Sleep: 5 = best (slept very well). 0 means "not answered". WaistCm 0 means "not measured".
type Checkin struct {
	At       time.Time `json:"at"`
	Fatigue  int       `json:"fatigue"`
	Sleep    int       `json:"sleep"`
	Soreness int       `json:"soreness"`
	Stress   int       `json:"stress"`
	Hunger   int       `json:"hunger"`
	WaistCm  float64   `json:"waist_cm"`
}

// Phase is the current diet phase as confirmed by the user.
// StartedAt is when this phase began; BlockStartedAt is when the whole fat-loss block began
// (a diet break inside a block does not reset it). Kind "" is treated as an unconfirmed deficit.
type Phase struct {
	Kind               string    `json:"kind"`
	StartedAt          time.Time `json:"started_at"`
	BlockStartedAt     time.Time `json:"block_started_at"`
	BlockStartWeightKg float64   `json:"block_start_weight_kg"`
	PrevBlockWeeks     float64   `json:"prev_block_weeks"`
}

// Hold blocks a lever until Until, set when the user accepts a recommendation on that lever.
type Hold struct {
	Lever string    `json:"lever"`
	Until time.Time `json:"until"`
}

// SourceIssue is a data source that needs the user (from source_status).
type SourceIssue struct {
	Source string `json:"source"` // garmin | myfitnesspal | wger | fitx
	Reason string `json:"reason"`
}

// Input is everything the engine looks at.
type Input struct {
	Now                    time.Time          `json:"now"`
	Body                   []BodyPoint        `json:"body"`
	Nutrition              []NutritionDay     `json:"nutrition"`
	GymDays                []string           `json:"gym_days"`
	Sets                   []SetEntry         `json:"sets"`
	Sessions               []string           `json:"sessions"`
	PlannedSessionsPerWeek float64            `json:"planned_sessions_per_week"`
	PlannedSetsPerMuscle   map[string]float64 `json:"planned_sets_per_muscle,omitempty"`
	Checkins               []Checkin          `json:"checkins"`
	Phase                  Phase              `json:"phase"`
	LastDeloadAt           time.Time          `json:"last_deload_at"`
	Holds                  []Hold             `json:"holds"`
	SourceIssues           []SourceIssue      `json:"source_issues"`
	// PrevBand is the target band of the previous run (0 = unknown). Used for hysteresis and P6.
	PrevBand int `json:"prev_band"`
}

// Recommendation is one item shown to the user.
type Recommendation struct {
	ID       string `json:"id"`       // catalogue ID, e.g. "E1"
	Category string `json:"category"` // data | recovery | phase | energy | macros | training
	Lever    string `json:"lever"`    // what it changes; one action per lever per run, holds apply per lever
	Title    string `json:"title"`
	Detail   string `json:"detail"`
	Refs     []int  `json:"refs"`
	Link     string `json:"link,omitempty"` // in-app link, e.g. /fix/garmin
}

// Verdict is the body-composition interpretation.
type Verdict struct {
	Code   string `json:"code"`
	Label  string `json:"label"`
	Weight string `json:"weight"`   // down_band | down_fast | down_slow | flat | up | unknown
	Str    string `json:"strength"` // up | stable | down | unknown
	Waist  string `json:"waist"`    // down | flat | up | unknown (falls back to BIA body fat)
	Refs   []int  `json:"refs"`
}

// TargetBand is the weekly loss rate (% body weight, positive = loss) the engine aims for.
type TargetBand struct {
	Band          int     `json:"band"` // 1 = highest body fat; 0 = flat default
	Name          string  `json:"name"`
	MinPctPerWeek float64 `json:"min_pct_per_week"`
	MaxPctPerWeek float64 `json:"max_pct_per_week"`
	Source        string  `json:"source"` // bodyfat | flat
}

// Result is the engine output.
type Result struct {
	EngineVersion string           `json:"engine_version"`
	Metrics       Metrics          `json:"metrics"`
	Verdict       Verdict          `json:"verdict"`
	TargetBand    TargetBand       `json:"target_band"`
	Phase         string           `json:"phase"`
	Actions       []Recommendation `json:"actions"`  // at most Config.MaxActions, one per lever
	Deferred      []Recommendation `json:"deferred"` // valid actions that did not fit this run
	Keep          []Recommendation `json:"keep"`     // "keep doing this"
	Info          []Recommendation `json:"info"`     // context, no change needed
}
