package recommend

import (
	"math"
	"time"
)

// All data here is synthetic.

var testNow = time.Date(2026, 11, 28, 8, 0, 0, 0, time.UTC)

// scenario describes a synthetic person; build turns it into an Input. The defaults are a clean,
// on-track deficit that produces no actions.
type scenario struct {
	lossPct     float64 // % body weight per week, positive = losing
	weighEvery  int     // weigh-in every N days
	bodyFat     float64
	bfJump      float64 // added to the latest body-fat reading
	strengthPct float64 // e1RM change per week, %
	setsPerEx   int     // sets per exercise per session
	split       bool    // each exercise once a week on its own day (instead of all twice a week)
	kcal        float64
	protein     float64
	carbs       float64
	fat         float64
	loggedFrac  float64
	waistSlope  float64 // cm per week (negative = shrinking)
	noWaist     bool
	planned     float64
	phase       Phase
	deloadWeeks float64            // weeks since last deload; 0 = unknown
	checkins    func(cs []Checkin) // mutate the default check-ins (sorted oldest → newest)
	issues      []SourceIssue
	holds       []Hold
	prevBand    int
}

func defaultScenario() scenario {
	return scenario{
		lossPct:     0.6,
		weighEvery:  1,
		bodyFat:     18,
		strengthPct: 1,
		setsPerEx:   5,
		kcal:        2400,
		protein:     170,
		carbs:       280,
		fat:         70,
		loggedFrac:  1,
		waistSlope:  -0.3,
		planned:     2,
		phase:       Phase{Kind: PhaseDeficit, StartedAt: testNow.Add(-28 * day), BlockStartedAt: testNow.Add(-28 * day)},
		deloadWeeks: 3,
	}
}

func testConfig() Config {
	c := DefaultConfig()
	c.Sex = "male"
	return c
}

const startWeight = 85.0

func weightAt(daysAgo int, lossPct float64) float64 {
	return startWeight * math.Pow(1-lossPct/100, -float64(daysAgo)/7)
}

func (s scenario) build() Input {
	in := Input{Now: testNow, PlannedSessionsPerWeek: s.planned, Phase: s.phase, SourceIssues: s.issues, Holds: s.holds, PrevBand: s.prevBand}
	if in.Phase.BlockStartWeightKg == 0 && !in.Phase.BlockStartedAt.IsZero() {
		in.Phase.BlockStartWeightKg = weightAt(int(daysBetween(in.Phase.BlockStartedAt, testNow)), s.lossPct)
	}
	if s.deloadWeeks > 0 {
		in.LastDeloadAt = testNow.Add(-time.Duration(s.deloadWeeks*7*24) * time.Hour)
	}

	// Body: 42 days, deterministic noise.
	for i := 41; i >= 0; i-- {
		if i%s.weighEvery != 0 {
			continue
		}
		bf := s.bodyFat + 0.2*math.Sin(float64(i)*2.3)
		if i == 0 {
			bf += s.bfJump
		}
		in.Body = append(in.Body, BodyPoint{
			At:         testNow.Add(-time.Duration(i) * day),
			WeightKg:   weightAt(i, s.lossPct) + 0.2*math.Sin(float64(i)*1.7),
			BodyFatPct: bf,
		})
	}

	// Nutrition: 30 days.
	for i := 0; i <= 30; i++ {
		if float64(i%10) >= s.loggedFrac*10 {
			continue
		}
		in.Nutrition = append(in.Nutrition, NutritionDay{
			Date: dateKey(testNow.Add(-time.Duration(i)*day), time.UTC), Kcal: s.kcal, ProteinG: s.protein, CarbsG: s.carbs, FatG: s.fat,
		})
	}

	// Training: 3 exercises over 56 days, 8 reps, e1RM progressing by strengthPct per week.
	muscles := [][]string{{"chest"}, {"back"}, {"legs"}}
	for i := 55; i >= 0; i-- {
		for ex := 0; ex < 3; ex++ {
			train := i%7 == 0 || i%7 == 3
			if s.split {
				train = i%7 == ex
			}
			if !train {
				continue
			}
			e1rm := 100 * (1 + s.strengthPct/100*(-float64(i)/7))
			date := dateKey(testNow.Add(-time.Duration(i)*day), time.UTC)
			for k := 0; k < s.setsPerEx; k++ {
				in.Sets = append(in.Sets, SetEntry{Date: date, ExerciseID: ex + 1, WeightKg: e1rm / (1 + 8.0/30), Reps: 8, Muscles: muscles[ex]})
			}
		}
	}

	// Check-ins every 4 days for 40 days, all fine, waist trending by waistSlope.
	for i := 40; i >= 0; i -= 4 {
		c := Checkin{At: testNow.Add(-time.Duration(i) * day), Fatigue: 2, Sleep: 4, Soreness: 2, Stress: 2, Hunger: 2}
		if !s.noWaist {
			c.WaistCm = 90 - s.waistSlope*float64(i)/7
		}
		in.Checkins = append(in.Checkins, c)
	}
	if s.checkins != nil {
		s.checkins(in.Checkins)
	}
	return in
}

// lastN applies f to the newest n check-ins.
func lastN(n int, f func(c *Checkin)) func([]Checkin) {
	return func(cs []Checkin) {
		for i := len(cs) - n; i < len(cs); i++ {
			f(&cs[i])
		}
	}
}
