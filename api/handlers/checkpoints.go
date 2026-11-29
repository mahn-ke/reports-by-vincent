package handlers

import (
	"encoding/json"
	"net/http"
	"time"
)

// Checkpoint is a frozen snapshot computed by the app; the API only stores it.
type Checkpoint struct {
	Week      string          `json:"week"`
	Reason    string          `json:"reason"`
	Version   string          `json:"version"`
	CreatedAt time.Time       `json:"created_at"`
	Snapshot  json.RawMessage `json:"snapshot"`
}

// ListCheckpoints returns all checkpoints, oldest first.
func (h *Handler) ListCheckpoints(w http.ResponseWriter, r *http.Request) {
	rows, err := h.db.Query(r.Context(),
		`SELECT week::text, reason, version, created_at, snapshot FROM checkpoints ORDER BY week`)
	if err != nil {
		http.Error(w, "query failed", http.StatusInternalServerError)
		return
	}
	defer rows.Close()
	out := []Checkpoint{}
	for rows.Next() {
		var c Checkpoint
		var snap []byte
		if err := rows.Scan(&c.Week, &c.Reason, &c.Version, &c.CreatedAt, &snap); err != nil {
			http.Error(w, "scan failed", http.StatusInternalServerError)
			return
		}
		c.Snapshot = snap
		out = append(out, c)
	}
	writeJSON(w, out)
}

// CreateCheckpoints inserts the given checkpoints; weeks that already exist are kept as they are.
func (h *Handler) CreateCheckpoints(w http.ResponseWriter, r *http.Request) {
	var in []Checkpoint
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		http.Error(w, "invalid JSON", http.StatusBadRequest)
		return
	}
	created := 0
	for _, c := range in {
		if _, err := time.Parse("2006-01-02", c.Week); err != nil || c.Reason == "" || c.Version == "" || len(c.Snapshot) == 0 {
			http.Error(w, "invalid checkpoint", http.StatusBadRequest)
			return
		}
		tag, err := h.db.Exec(r.Context(),
			`INSERT INTO checkpoints (week, reason, version, snapshot) VALUES ($1::date, $2, $3, $4)
			 ON CONFLICT (week) DO NOTHING`, c.Week, c.Reason, c.Version, []byte(c.Snapshot))
		if err != nil {
			http.Error(w, "insert failed", http.StatusInternalServerError)
			return
		}
		created += int(tag.RowsAffected())
	}
	writeJSON(w, map[string]int{"created": created})
}

// DeleteCheckpoints removes all checkpoints so the app regenerates them from the current data.
func (h *Handler) DeleteCheckpoints(w http.ResponseWriter, r *http.Request) {
	if _, err := h.db.Exec(r.Context(), `DELETE FROM checkpoints`); err != nil {
		http.Error(w, "delete failed", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusOK)
}
