package handlers

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
)

// SourceStatus is the health of one data source (garmin, myfitnesspal, wger, fitx).
type SourceStatus struct {
	Source         string     `json:"source"`
	State          string     `json:"state"`
	Reason         string     `json:"reason"`
	Message        string     `json:"message"`
	Since          time.Time  `json:"since"`
	LastSuccessAt  *time.Time `json:"last_success_at"`
	LastNotifiedAt *time.Time `json:"last_notified_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
	// PrevState is only set in the response to PutSourceStatus: the state before this update.
	PrevState string `json:"prev_state,omitempty"`
}

var sourceStates = map[string]bool{"ok": true, "needs_action": true, "error": true}

const sourceStatusCols = `source, state, reason, message, since, last_success_at, last_notified_at, updated_at`

func scanSourceStatus(row interface{ Scan(...any) error }, s *SourceStatus) error {
	return row.Scan(&s.Source, &s.State, &s.Reason, &s.Message, &s.Since, &s.LastSuccessAt, &s.LastNotifiedAt, &s.UpdatedAt)
}

func (h *Handler) ListSourceStatus(w http.ResponseWriter, r *http.Request) {
	rows, err := h.db.Query(r.Context(), `SELECT `+sourceStatusCols+` FROM source_status ORDER BY source`)
	if err != nil {
		http.Error(w, "query failed", http.StatusInternalServerError)
		return
	}
	defer rows.Close()
	out := []SourceStatus{}
	for rows.Next() {
		var s SourceStatus
		if err := scanSourceStatus(rows, &s); err != nil {
			http.Error(w, "scan failed", http.StatusInternalServerError)
			return
		}
		out = append(out, s)
	}
	writeJSON(w, out)
}

// PutSourceStatus records the outcome of a sync. "since" only moves when the state changes;
// last_success_at moves on every "ok". The response carries prev_state so the caller can
// tell a fresh failure from a repeated one.
func (h *Handler) PutSourceStatus(w http.ResponseWriter, r *http.Request) {
	source := chi.URLParam(r, "source")
	var in SourceStatus
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || !sourceStates[in.State] || source == "" {
		http.Error(w, "invalid status", http.StatusBadRequest)
		return
	}
	if len(in.Message) > 500 {
		in.Message = in.Message[:500]
	}
	var out SourceStatus
	err := h.db.QueryRow(r.Context(), `
		WITH prev AS (SELECT state FROM source_status WHERE source = $1)
		INSERT INTO source_status (source, state, reason, message, since, last_success_at, updated_at)
		VALUES ($1, $2, $3, $4, NOW(), CASE WHEN $2 = 'ok' THEN NOW() END, NOW())
		ON CONFLICT (source) DO UPDATE SET
			state = EXCLUDED.state, reason = EXCLUDED.reason, message = EXCLUDED.message,
			since = CASE WHEN source_status.state = EXCLUDED.state THEN source_status.since ELSE NOW() END,
			last_success_at = COALESCE(EXCLUDED.last_success_at, source_status.last_success_at),
			updated_at = NOW()
		RETURNING `+sourceStatusCols+`, COALESCE((SELECT state FROM prev), '')`,
		source, in.State, in.Reason, in.Message).
		Scan(&out.Source, &out.State, &out.Reason, &out.Message, &out.Since, &out.LastSuccessAt,
			&out.LastNotifiedAt, &out.UpdatedAt, &out.PrevState)
	if err != nil {
		http.Error(w, "upsert failed", http.StatusInternalServerError)
		return
	}
	writeJSON(w, out)
}

// MarkSourceNotified stamps last_notified_at after a notification went out.
func (h *Handler) MarkSourceNotified(w http.ResponseWriter, r *http.Request) {
	if _, err := h.db.Exec(r.Context(),
		`UPDATE source_status SET last_notified_at = NOW() WHERE source = $1`, chi.URLParam(r, "source")); err != nil {
		http.Error(w, "update failed", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusOK)
}
