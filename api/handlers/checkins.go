package handlers

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
)

// Checkin is the short wellness questionnaire answered after a weigh-in.
// Scales are 1–5; fatigue, soreness, stress, hunger: 5 = worst; sleep: 5 = best.
type Checkin struct {
	ID          string     `json:"id"`
	MeasuredAt  time.Time  `json:"measured_at"`
	Day         string     `json:"day"`
	CreatedAt   time.Time  `json:"created_at"`
	CompletedAt *time.Time `json:"completed_at"`
	Fatigue     *int       `json:"fatigue"`
	Sleep       *int       `json:"sleep"`
	Soreness    *int       `json:"soreness"`
	Stress      *int       `json:"stress"`
	Hunger      *int       `json:"hunger"`
	WaistCm     *float64   `json:"waist_cm"`
	Note        string     `json:"note"`
}

const checkinCols = `id::text, measured_at, day::text, created_at, completed_at, fatigue, sleep, soreness, stress, hunger, waist_cm::float8, note`

func scanCheckin(row interface{ Scan(...any) error }, c *Checkin) error {
	return row.Scan(&c.ID, &c.MeasuredAt, &c.Day, &c.CreatedAt, &c.CompletedAt,
		&c.Fatigue, &c.Sleep, &c.Soreness, &c.Stress, &c.Hunger, &c.WaistCm, &c.Note)
}

// CreateCheckin opens the check-in for a weigh-in day. One per day: a second weigh-in the
// same day returns the existing check-in with created=false.
func (h *Handler) CreateCheckin(w http.ResponseWriter, r *http.Request) {
	var in struct {
		MeasuredAt time.Time `json:"measured_at"`
		Day        string    `json:"day"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.MeasuredAt.IsZero() || in.Day == "" {
		http.Error(w, "invalid JSON", http.StatusBadRequest)
		return
	}
	var id string
	err := h.db.QueryRow(r.Context(),
		`INSERT INTO checkins (measured_at, day) VALUES ($1, $2::date)
		 ON CONFLICT (day) DO NOTHING RETURNING id::text`, in.MeasuredAt, in.Day).Scan(&id)
	created := true
	if errors.Is(err, pgx.ErrNoRows) {
		created = false
		err = h.db.QueryRow(r.Context(), `SELECT id::text FROM checkins WHERE day = $1::date`, in.Day).Scan(&id)
	}
	if err != nil {
		http.Error(w, "insert failed", http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{"id": id, "created": created})
}

func (h *Handler) GetCheckin(w http.ResponseWriter, r *http.Request) {
	var c Checkin
	err := scanCheckin(h.db.QueryRow(r.Context(),
		`SELECT `+checkinCols+` FROM checkins WHERE id::text = $1`, chi.URLParam(r, "id")), &c)
	if errors.Is(err, pgx.ErrNoRows) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if err != nil {
		http.Error(w, "query failed", http.StatusInternalServerError)
		return
	}
	writeJSON(w, c)
}

// LatestCheckin returns the newest check-in, answered or not, so the app can link to it
// without a notification (e.g. to add a waist measurement).
func (h *Handler) LatestCheckin(w http.ResponseWriter, r *http.Request) {
	var c Checkin
	err := scanCheckin(h.db.QueryRow(r.Context(),
		`SELECT `+checkinCols+` FROM checkins ORDER BY measured_at DESC LIMIT 1`), &c)
	if errors.Is(err, pgx.ErrNoRows) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if err != nil {
		http.Error(w, "query failed", http.StatusInternalServerError)
		return
	}
	writeJSON(w, c)
}

// ListCheckins returns completed check-ins, oldest first.
func (h *Handler) ListCheckins(w http.ResponseWriter, r *http.Request) {
	rows, err := h.db.Query(r.Context(),
		`SELECT `+checkinCols+` FROM checkins WHERE completed_at IS NOT NULL ORDER BY measured_at`)
	if err != nil {
		http.Error(w, "query failed", http.StatusInternalServerError)
		return
	}
	defer rows.Close()
	out := []Checkin{}
	for rows.Next() {
		var c Checkin
		if err := scanCheckin(rows, &c); err != nil {
			http.Error(w, "scan failed", http.StatusInternalServerError)
			return
		}
		out = append(out, c)
	}
	writeJSON(w, out)
}

func validScale(v *int) bool { return v != nil && *v >= 1 && *v <= 5 }

// CompleteCheckin stores the answers. Answers can be corrected by submitting again.
func (h *Handler) CompleteCheckin(w http.ResponseWriter, r *http.Request) {
	var c Checkin
	if err := json.NewDecoder(r.Body).Decode(&c); err != nil ||
		!validScale(c.Fatigue) || !validScale(c.Sleep) || !validScale(c.Soreness) ||
		!validScale(c.Stress) || !validScale(c.Hunger) ||
		(c.WaistCm != nil && (*c.WaistCm < 40 || *c.WaistCm > 250)) {
		http.Error(w, "invalid check-in", http.StatusBadRequest)
		return
	}
	if len(c.Note) > 1000 {
		c.Note = c.Note[:1000]
	}
	tag, err := h.db.Exec(r.Context(),
		`UPDATE checkins SET completed_at = NOW(), fatigue = $2, sleep = $3, soreness = $4, stress = $5,
		   hunger = $6, waist_cm = $7, note = $8 WHERE id::text = $1`,
		chi.URLParam(r, "id"), *c.Fatigue, *c.Sleep, *c.Soreness, *c.Stress, *c.Hunger, c.WaistCm, c.Note)
	if err != nil {
		http.Error(w, "update failed", http.StatusInternalServerError)
		return
	}
	if tag.RowsAffected() == 0 {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	w.WriteHeader(http.StatusOK)
}

// --- Recommendation runs ---

type RecommendationRun struct {
	ID            int64           `json:"id"`
	CheckinID     *string         `json:"checkin_id"`
	CreatedAt     time.Time       `json:"created_at"`
	EngineVersion string          `json:"engine_version"`
	Phase         string          `json:"phase"`
	Result        json.RawMessage `json:"result"`
	Actions       []RecAction     `json:"actions"`
}

type RecAction struct {
	RunID     int64     `json:"run_id"`
	RecID     string    `json:"rec_id"`
	Lever     string    `json:"lever"`
	Decision  string    `json:"decision"`
	DecidedAt time.Time `json:"decided_at"`
}

func (h *Handler) CreateRecommendationRun(w http.ResponseWriter, r *http.Request) {
	var in RecommendationRun
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.EngineVersion == "" || len(in.Result) == 0 {
		http.Error(w, "invalid JSON", http.StatusBadRequest)
		return
	}
	var id int64
	if err := h.db.QueryRow(r.Context(),
		`INSERT INTO recommendation_runs (checkin_id, engine_version, phase, result)
		 VALUES ($1::uuid, $2, $3, $4) RETURNING id`,
		in.CheckinID, in.EngineVersion, in.Phase, []byte(in.Result)).Scan(&id); err != nil {
		http.Error(w, "insert failed", http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]int64{"id": id})
}

// GetRecommendationRun returns one run ("latest" for the newest) with the user's decisions.
func (h *Handler) GetRecommendationRun(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	q := `SELECT id, checkin_id::text, created_at, engine_version, phase, result FROM recommendation_runs `
	var row pgx.Row
	if id == "latest" {
		row = h.db.QueryRow(r.Context(), q+`ORDER BY id DESC LIMIT 1`)
	} else {
		n, err := strconv.ParseInt(id, 10, 64)
		if err != nil {
			http.Error(w, "invalid id", http.StatusBadRequest)
			return
		}
		row = h.db.QueryRow(r.Context(), q+`WHERE id = $1`, n)
	}
	var run RecommendationRun
	var result []byte
	err := row.Scan(&run.ID, &run.CheckinID, &run.CreatedAt, &run.EngineVersion, &run.Phase, &result)
	if errors.Is(err, pgx.ErrNoRows) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if err != nil {
		http.Error(w, "query failed", http.StatusInternalServerError)
		return
	}
	run.Result = result
	actions, err := h.queryActions(r, `WHERE run_id = $1`, run.ID)
	if err != nil {
		http.Error(w, "query failed", http.StatusInternalServerError)
		return
	}
	run.Actions = actions
	writeJSON(w, run)
}

func (h *Handler) queryActions(r *http.Request, where string, args ...any) ([]RecAction, error) {
	rows, err := h.db.Query(r.Context(),
		`SELECT run_id, rec_id, lever, decision, decided_at FROM recommendation_actions `+where+` ORDER BY decided_at`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RecAction{}
	for rows.Next() {
		var a RecAction
		if err := rows.Scan(&a.RunID, &a.RecID, &a.Lever, &a.Decision, &a.DecidedAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// DecideRecommendation records "I did this" (accepted) or "Skip" for one action card.
func (h *Handler) DecideRecommendation(w http.ResponseWriter, r *http.Request) {
	runID, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	var a RecAction
	if err != nil || json.NewDecoder(r.Body).Decode(&a) != nil || a.RecID == "" ||
		(a.Decision != "accepted" && a.Decision != "skipped") {
		http.Error(w, "invalid decision", http.StatusBadRequest)
		return
	}
	if _, err := h.db.Exec(r.Context(),
		`INSERT INTO recommendation_actions (run_id, rec_id, lever, decision) VALUES ($1, $2, $3, $4)
		 ON CONFLICT (run_id, rec_id) DO UPDATE SET decision = EXCLUDED.decision, lever = EXCLUDED.lever, decided_at = NOW()`,
		runID, a.RecID, a.Lever, a.Decision); err != nil {
		http.Error(w, "insert failed", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusOK)
}

// ListAcceptedActions returns accepted actions of the last 90 days (they hold their lever).
func (h *Handler) ListAcceptedActions(w http.ResponseWriter, r *http.Request) {
	actions, err := h.queryActions(r, `WHERE decision = 'accepted' AND decided_at > NOW() - INTERVAL '90 days'`)
	if err != nil {
		http.Error(w, "query failed", http.StatusInternalServerError)
		return
	}
	writeJSON(w, actions)
}

// --- Phases ---

type Phase struct {
	ID            int64      `json:"id"`
	Kind          string     `json:"kind"`
	StartedAt     time.Time  `json:"started_at"`
	EndedAt       *time.Time `json:"ended_at"`
	StartWeightKg *float64   `json:"start_weight_kg"`
}

var phaseKinds = map[string]bool{"deficit": true, "diet_break": true, "maintenance": true, "recomp": true}

// ListPhases returns all phases, newest first.
func (h *Handler) ListPhases(w http.ResponseWriter, r *http.Request) {
	rows, err := h.db.Query(r.Context(),
		`SELECT id, kind, started_at, ended_at, start_weight_kg::float8 FROM phases ORDER BY started_at DESC`)
	if err != nil {
		http.Error(w, "query failed", http.StatusInternalServerError)
		return
	}
	defer rows.Close()
	out := []Phase{}
	for rows.Next() {
		var p Phase
		if err := rows.Scan(&p.ID, &p.Kind, &p.StartedAt, &p.EndedAt, &p.StartWeightKg); err != nil {
			http.Error(w, "scan failed", http.StatusInternalServerError)
			return
		}
		out = append(out, p)
	}
	writeJSON(w, out)
}

// StartPhase closes the open phase and opens a new one.
func (h *Handler) StartPhase(w http.ResponseWriter, r *http.Request) {
	var p Phase
	if err := json.NewDecoder(r.Body).Decode(&p); err != nil || !phaseKinds[p.Kind] {
		http.Error(w, "invalid phase", http.StatusBadRequest)
		return
	}
	tx, err := h.db.Begin(r.Context())
	if err != nil {
		http.Error(w, "tx failed", http.StatusInternalServerError)
		return
	}
	defer tx.Rollback(r.Context())
	if _, err := tx.Exec(r.Context(), `UPDATE phases SET ended_at = NOW() WHERE ended_at IS NULL`); err != nil {
		http.Error(w, "update failed", http.StatusInternalServerError)
		return
	}
	if _, err := tx.Exec(r.Context(),
		`INSERT INTO phases (kind, start_weight_kg) VALUES ($1, $2)`, p.Kind, p.StartWeightKg); err != nil {
		http.Error(w, "insert failed", http.StatusInternalServerError)
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		http.Error(w, "commit failed", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusOK)
}
