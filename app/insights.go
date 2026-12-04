package main

import (
	"context"
	"encoding/json"
	"fmt"
	"html/template"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/mahn-ke/reports-by-vincent/app/recommend"
)

// Glue between the stored data and the pure recommendation engine (app/recommend).

type Checkin struct {
	ID          string     `json:"id"`
	MeasuredAt  time.Time  `json:"measured_at"`
	Day         string     `json:"day"`
	CompletedAt *time.Time `json:"completed_at"`
	Fatigue     *int       `json:"fatigue"`
	Sleep       *int       `json:"sleep"`
	Soreness    *int       `json:"soreness"`
	Stress      *int       `json:"stress"`
	Hunger      *int       `json:"hunger"`
	WaistCm     *float64   `json:"waist_cm"`
	Note        string     `json:"note"`
}

type Phase struct {
	ID            int64      `json:"id"`
	Kind          string     `json:"kind"`
	StartedAt     time.Time  `json:"started_at"`
	EndedAt       *time.Time `json:"ended_at"`
	StartWeightKg *float64   `json:"start_weight_kg"`
}

type RecAction struct {
	RunID     int64     `json:"run_id"`
	RecID     string    `json:"rec_id"`
	Lever     string    `json:"lever"`
	Decision  string    `json:"decision"`
	DecidedAt time.Time `json:"decided_at"`
}

type RecommendationRun struct {
	ID            int64            `json:"id"`
	CheckinID     *string          `json:"checkin_id"`
	CreatedAt     time.Time        `json:"created_at"`
	EngineVersion string           `json:"engine_version"`
	Phase         string           `json:"phase"`
	Result        recommend.Result `json:"result"`
	Actions       []RecAction      `json:"actions"`
}

// Score rates the run with the current scoring rules (also works for runs stored before scoring existed).
func (r RecommendationRun) Score() recommend.Scorecard {
	return recommend.ScoreOf(r.Result, engineConfig())
}

// phaseForRec maps phase recommendations to the phase that accepting them starts.
var phaseForRec = map[string]string{
	"P1": recommend.PhaseDietBreak,
	"P3": recommend.PhaseMaintenance,
	"P4": recommend.PhaseDeficit,
	"P5": recommend.PhaseRecomp,
}

func intOr0(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}

func engineConfig() recommend.Config {
	cfg := recommend.DefaultConfig()
	cfg.Sex = profileSex()
	return cfg
}

// buildInput loads everything the engine needs from the internal API.
func (a *App) buildInput(ctx context.Context, now time.Time) (recommend.Input, error) {
	var (
		body      []BodyMeasurement
		nutrition []NutritionLog
		training  []TrainingLog
		entries   []WorkoutLogEntry
		exercises []WorkoutExercise
		sessions  []WorkoutSession
		plan      []WorkoutPlanDay
		checkins  []Checkin
		phases    []Phase
		accepted  []RecAction
		statuses  []SourceStatus
	)
	loads := []struct {
		path string
		out  any
	}{
		{"/internal/body", &body}, {"/internal/nutrition", &nutrition}, {"/internal/training", &training},
		{"/internal/workout/entries", &entries}, {"/internal/workout/exercises", &exercises},
		{"/internal/workout/sessions", &sessions}, {"/internal/workout/plan", &plan},
		{"/internal/checkins", &checkins}, {"/internal/phases", &phases},
		{"/internal/recommendation-actions/accepted", &accepted}, {"/internal/source-status", &statuses},
	}
	for _, l := range loads {
		if err := a.apiGet(ctx, l.path, l.out); err != nil {
			return recommend.Input{}, fmt.Errorf("load %s: %w", l.path, err)
		}
	}

	entries = applyLoads(entries, body, profileAssisted()) // working load of assisted and bodyweight sets
	cfg := engineConfig()
	in := recommend.Input{Now: now}
	for _, b := range body {
		in.Body = append(in.Body, recommend.BodyPoint{At: b.MeasuredAt, WeightKg: b.Weight, BodyFatPct: b.BodyFat, MuscleKg: b.SkeletalMuscleMass})
	}
	for _, n := range nutrition {
		in.Nutrition = append(in.Nutrition, recommend.NutritionDay{Date: n.Date, Kcal: n.Calories, ProteinG: n.Protein, CarbsG: n.Carbs, FatG: n.Fat})
	}
	for _, t := range training {
		in.GymDays = append(in.GymDays, t.Date)
	}
	muscles := map[int][]string{}
	for _, e := range exercises {
		for _, m := range e.Muscles {
			muscles[e.ID] = append(muscles[e.ID], muscleLabel(m))
		}
	}
	for _, e := range entries {
		in.Sets = append(in.Sets, recommend.SetEntry{Date: e.Date, ExerciseID: e.ExerciseID, WeightKg: e.Weight, Reps: e.Repetitions, Timed: e.Timed, Muscles: muscles[e.ExerciseID]})
	}
	for _, s := range sessions {
		in.Sessions = append(in.Sessions, s.Date)
	}
	in.PlannedSessionsPerWeek = plannedSessionsPerWeek(plan)
	for _, c := range checkins {
		ci := recommend.Checkin{At: c.MeasuredAt, Fatigue: intOr0(c.Fatigue), Sleep: intOr0(c.Sleep),
			Soreness: intOr0(c.Soreness), Stress: intOr0(c.Stress), Hunger: intOr0(c.Hunger)}
		if c.WaistCm != nil {
			ci.WaistCm = *c.WaistCm
		}
		in.Checkins = append(in.Checkins, ci)
	}
	in.Phase = phaseInput(phases)
	for _, act := range accepted {
		if act.Lever != "" {
			in.Holds = append(in.Holds, recommend.Hold{Lever: act.Lever, Until: act.DecidedAt.AddDate(0, 0, cfg.HoldDays)})
		}
		if act.RecID == "T5" && act.DecidedAt.After(in.LastDeloadAt) {
			in.LastDeloadAt = act.DecidedAt
		}
	}
	for _, s := range statuses {
		if s.State == "needs_action" || s.Reason == "stale" {
			in.SourceIssues = append(in.SourceIssues, recommend.SourceIssue{Source: s.Source, Reason: s.Reason})
		}
	}
	var prev RecommendationRun
	if _, err := a.apiGetStatus(ctx, "/internal/recommendation-runs/latest", &prev); err == nil {
		in.PrevBand = prev.Result.TargetBand.Band
	}
	return in, nil
}

// plannedSessionsPerWeek counts the training days of the routine(s) in the plan, assuming a
// routine repeats weekly; with several routines the average is used.
func plannedSessionsPerWeek(plan []WorkoutPlanDay) float64 {
	perRoutine := map[int]int{}
	for _, d := range plan {
		if !d.IsRest {
			perRoutine[d.RoutineID]++
		}
	}
	if len(perRoutine) == 0 {
		return 0
	}
	total := 0
	for _, n := range perRoutine {
		total += n
	}
	return float64(total) / float64(len(perRoutine))
}

// phaseInput derives the engine's phase from the phase history (newest first).
// A fat-loss block is the run of consecutive deficit/diet_break phases.
func phaseInput(phases []Phase) recommend.Phase {
	sort.Slice(phases, func(i, j int) bool { return phases[i].StartedAt.After(phases[j].StartedAt) })
	if len(phases) == 0 || phases[0].EndedAt != nil {
		return recommend.Phase{}
	}
	cur := phases[0]
	p := recommend.Phase{Kind: cur.Kind, StartedAt: cur.StartedAt}
	inBlock := func(k string) bool { return k == recommend.PhaseDeficit || k == recommend.PhaseDietBreak }

	if inBlock(cur.Kind) {
		start := 0
		for i := 1; i < len(phases) && inBlock(phases[i].Kind); i++ {
			start = i
		}
		p.BlockStartedAt = phases[start].StartedAt
		if phases[start].StartWeightKg != nil {
			p.BlockStartWeightKg = *phases[start].StartWeightKg
		}
		return p
	}
	// Maintenance/recomp: how long was the block before it?
	if len(phases) > 1 && inBlock(phases[1].Kind) {
		start := 1
		for i := 2; i < len(phases) && inBlock(phases[i].Kind); i++ {
			start = i
		}
		p.PrevBlockWeeks = cur.StartedAt.Sub(phases[start].StartedAt).Hours() / (24 * 7)
	}
	return p
}

// runEngine evaluates and stores a snapshot; it returns the run id.
func (a *App) runEngine(ctx context.Context, checkinID *string) (int64, error) {
	in, err := a.buildInput(ctx, time.Now())
	if err != nil {
		return 0, err
	}
	res := recommend.Evaluate(in, engineConfig())
	resJSON, _ := json.Marshal(res)
	var out struct {
		ID int64 `json:"id"`
	}
	err = a.apiPost(ctx, "/internal/recommendation-runs", map[string]any{
		"checkin_id": checkinID, "engine_version": res.EngineVersion, "phase": res.Phase, "result": json.RawMessage(resJSON),
	}, &out)
	return out.ID, err
}

// --- Check-in ---

type checkinPageData struct {
	CSRF    string
	Checkin Checkin
	Scales  []checkinScale
	Error   string
}

type checkinScale struct {
	Name, Label, Low, High string
	Value                  int
}

func checkinScales(c Checkin) []checkinScale {
	return []checkinScale{
		{"fatigue", "How fatigued are you?", "fresh", "exhausted", intOr0(c.Fatigue)},
		{"sleep", "How did you sleep?", "badly", "very well", intOr0(c.Sleep)},
		{"soreness", "Muscle soreness?", "none", "very sore", intOr0(c.Soreness)},
		{"stress", "Stress level?", "relaxed", "very stressed", intOr0(c.Stress)},
		{"hunger", "Hunger, the last few days?", "rarely hungry", "constantly hungry", intOr0(c.Hunger)},
	}
}

func (a *App) loadCheckin(w http.ResponseWriter, r *http.Request) (Checkin, bool) {
	var c Checkin
	status, err := a.apiGetStatus(r.Context(), "/internal/checkins/"+chi.URLParam(r, "id"), &c)
	if status == http.StatusNotFound {
		http.NotFound(w, r)
		return c, false
	}
	if err != nil {
		http.Error(w, "failed to load check-in", http.StatusInternalServerError)
		return c, false
	}
	return c, true
}

func (a *App) handleCheckin(w http.ResponseWriter, r *http.Request) {
	c, ok := a.loadCheckin(w, r)
	if !ok {
		return
	}
	renderTemplate(w, "checkin", checkinPageData{CSRF: a.csrfToken(w, r), Checkin: c, Scales: checkinScales(c)})
}

// handleCheckinLatest redirects to the newest check-in, so it can be opened (or corrected, e.g.
// to add a waist measurement) without the weigh-in notification.
func (a *App) handleCheckinLatest(w http.ResponseWriter, r *http.Request) {
	var c Checkin
	status, err := a.apiGetStatus(r.Context(), "/internal/checkins/latest", &c)
	if status == http.StatusNotFound {
		http.Error(w, "no check-in yet: one is created with the first weigh-in of a day", http.StatusNotFound)
		return
	}
	if err != nil {
		http.Error(w, "failed to load check-in", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, "/checkin/"+url.PathEscape(c.ID), http.StatusFound)
}

func (a *App) handleCheckinSubmit(w http.ResponseWriter, r *http.Request) {
	c, ok := a.loadCheckin(w, r)
	if !ok {
		return
	}
	answers := map[string]any{"note": r.FormValue("note")}
	for _, s := range checkinScales(Checkin{}) {
		v, err := strconv.Atoi(r.FormValue(s.Name))
		if err != nil || v < 1 || v > 5 {
			renderTemplate(w, "checkin", checkinPageData{CSRF: a.csrfToken(w, r), Checkin: c, Scales: checkinScales(c),
				Error: "Please answer all five questions."})
			return
		}
		answers[s.Name] = v
	}
	if raw := r.FormValue("waist_cm"); raw != "" {
		v, err := strconv.ParseFloat(raw, 64)
		if err != nil || v < 40 || v > 250 {
			renderTemplate(w, "checkin", checkinPageData{CSRF: a.csrfToken(w, r), Checkin: c, Scales: checkinScales(c),
				Error: "Waist must be in centimetres (40–250), or empty."})
			return
		}
		answers["waist_cm"] = math.Round(v*2) / 2
	}
	if err := a.apiPost(r.Context(), "/internal/checkins/"+c.ID, answers, nil); err != nil {
		slog.Warn("saving check-in failed", "err", err)
		http.Error(w, "saving the check-in failed", http.StatusInternalServerError)
		return
	}
	id, err := a.runEngine(r.Context(), &c.ID)
	if err != nil {
		slog.Error("recommendation run failed", "err", err)
		http.Error(w, "check-in saved, but the analysis failed — try /insights later", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/insights/%d", id), http.StatusFound)
}

// --- Insights ---

type insightsPageData struct {
	CSRF       string
	Run        *RecommendationRun
	Decisions  map[string]string
	Phases     []string
	Trend      template.JS // [{x,y,t}] weight + trend for the chart
	PhaseRecs  map[string]string
	PhaseUnset bool // no phase recorded yet: the engine assumes a deficit
}

func (a *App) handleInsights(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if id == "" {
		id = "latest"
	}
	var run RecommendationRun
	status, err := a.apiGetStatus(r.Context(), "/internal/recommendation-runs/"+id, &run)
	data := insightsPageData{CSRF: a.csrfToken(w, r), Decisions: map[string]string{}, PhaseRecs: phaseForRec,
		Phases: []string{recommend.PhaseDeficit, recommend.PhaseDietBreak, recommend.PhaseMaintenance, recommend.PhaseRecomp}}
	switch {
	case status == http.StatusNotFound && id == "latest":
		// No run yet: the page offers "Analyse now".
	case status == http.StatusNotFound:
		http.NotFound(w, r)
		return
	case err != nil:
		http.Error(w, "failed to load insights", http.StatusInternalServerError)
		return
	default:
		data.Run = &run
		for _, act := range run.Actions {
			data.Decisions[act.RecID] = act.Decision
		}
	}
	var phases []Phase
	if err := a.apiGet(r.Context(), "/internal/phases", &phases); err == nil {
		data.PhaseUnset = phaseInput(phases).Kind == ""
	}
	data.Trend = a.weightTrendJSON(r.Context())
	renderTemplate(w, "insights", data)
}

// weightTrendJSON returns the last 12 weeks of weigh-ins with an exponentially smoothed trend.
func (a *App) weightTrendJSON(ctx context.Context) template.JS {
	var body []BodyMeasurement
	a.apiGet(ctx, "/internal/body", &body)
	type pt struct {
		X string  `json:"x"`
		Y float64 `json:"y"`
		T float64 `json:"t"`
	}
	var pts []pt
	trend, cutoff := 0.0, time.Now().AddDate(0, 0, -84)
	for _, b := range body {
		if b.Weight <= 0 {
			continue
		}
		if trend == 0 {
			trend = b.Weight
		} else {
			trend += 0.1 * (b.Weight - trend)
		}
		if b.MeasuredAt.After(cutoff) {
			pts = append(pts, pt{X: b.MeasuredAt.Format("2006-01-02"), Y: b.Weight, T: math.Round(trend*10) / 10})
		}
	}
	j, _ := json.Marshal(pts)
	return template.JS(j)
}

func (a *App) handleInsightsRun(w http.ResponseWriter, r *http.Request) {
	id, err := a.runEngine(r.Context(), nil)
	if err != nil {
		slog.Error("recommendation run failed", "err", err)
		http.Error(w, "analysis failed", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/insights/%d", id), http.StatusFound)
}

// handleInsightsDecide records "I did this" / "Skip". Accepting a phase recommendation starts that phase.
func (a *App) handleInsightsDecide(w http.ResponseWriter, r *http.Request) {
	runID := chi.URLParam(r, "id")
	var run RecommendationRun
	if _, err := a.apiGetStatus(r.Context(), "/internal/recommendation-runs/"+runID, &run); err != nil {
		http.NotFound(w, r)
		return
	}
	recID, decision := r.FormValue("rec_id"), r.FormValue("decision")
	var rec *recommend.Recommendation
	for _, list := range [][]recommend.Recommendation{run.Result.Actions, run.Result.Deferred} {
		for i := range list {
			if list[i].ID == recID {
				rec = &list[i]
			}
		}
	}
	if rec == nil || (decision != "accepted" && decision != "skipped") {
		http.Error(w, "unknown recommendation", http.StatusBadRequest)
		return
	}
	if err := a.apiPost(r.Context(), "/internal/recommendation-runs/"+runID+"/actions",
		map[string]string{"rec_id": rec.ID, "lever": rec.Lever, "decision": decision}, nil); err != nil {
		http.Error(w, "saving failed", http.StatusInternalServerError)
		return
	}
	if kind, ok := phaseForRec[rec.ID]; ok && decision == "accepted" {
		if err := a.startPhase(r.Context(), kind, run.Result.Metrics.TrendWeightKg); err != nil {
			slog.Warn("starting phase failed", "err", err)
		}
	}
	http.Redirect(w, r, "/insights/"+runID, http.StatusFound)
}

func (a *App) startPhase(ctx context.Context, kind string, trendWeight float64) error {
	payload := map[string]any{"kind": kind}
	if trendWeight > 0 {
		payload["start_weight_kg"] = math.Round(trendWeight*10) / 10
	}
	return a.apiPost(ctx, "/internal/phases", payload, nil)
}

// handleInsightsPhase sets the current phase by hand (e.g. the first time).
func (a *App) handleInsightsPhase(w http.ResponseWriter, r *http.Request) {
	kind := r.FormValue("kind")
	var latest RecommendationRun
	a.apiGetStatus(r.Context(), "/internal/recommendation-runs/latest", &latest)
	if err := a.startPhase(r.Context(), kind, latest.Result.Metrics.TrendWeightKg); err != nil {
		http.Error(w, "invalid phase", http.StatusBadRequest)
		return
	}
	http.Redirect(w, r, "/insights?phase=set", http.StatusFound)
}

// refsHTML renders reference numbers as superscript links to /help/references.
func refsHTML(refs []int) template.HTML {
	if len(refs) == 0 {
		return ""
	}
	out := `<sup class="refs">`
	for i, n := range refs {
		if i > 0 {
			out += "˒"
		}
		out += fmt.Sprintf(`<a href="/help/references#ref-%d" class="text-decoration-none">%s</a>`, n, recommend.Superscript([]int{n}))
	}
	return template.HTML(out + "</sup>")
}

var phaseLabels = map[string]string{
	recommend.PhaseDeficit:     "Fat-loss block (deficit)",
	recommend.PhaseDietBreak:   "Diet break (maintenance calories)",
	recommend.PhaseMaintenance: "Maintenance phase",
	recommend.PhaseRecomp:      "Recomposition / lean maintenance",
	"":                         "Not set",
}
