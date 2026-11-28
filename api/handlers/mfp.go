package handlers

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
)

// MFPSession is the MyFitnessPal session cookie the jobs worker keeps alive. Internal only.
type MFPSession struct {
	SessionToken string     `json:"session_token"`
	SourceHash   string     `json:"source_hash"`
	ExpiresAt    *time.Time `json:"expires_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
}

func (h *Handler) GetMFPSession(w http.ResponseWriter, r *http.Request) {
	var s MFPSession
	err := h.db.QueryRow(r.Context(),
		`SELECT session_token, source_hash, expires_at, updated_at FROM mfp_session WHERE id = 1`).
		Scan(&s.SessionToken, &s.SourceHash, &s.ExpiresAt, &s.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		http.Error(w, "no session", http.StatusNotFound)
		return
	}
	if err != nil {
		http.Error(w, "query failed", http.StatusInternalServerError)
		return
	}
	writeJSON(w, s)
}

func (h *Handler) PutMFPSession(w http.ResponseWriter, r *http.Request) {
	var s MFPSession
	if err := json.NewDecoder(r.Body).Decode(&s); err != nil || s.SessionToken == "" || s.SourceHash == "" {
		http.Error(w, "invalid JSON", http.StatusBadRequest)
		return
	}
	if _, err := h.db.Exec(r.Context(),
		`INSERT INTO mfp_session (id, session_token, source_hash, expires_at, updated_at)
		 VALUES (1, $1, $2, $3, NOW())
		 ON CONFLICT (id) DO UPDATE SET session_token = EXCLUDED.session_token,
		   source_hash = EXCLUDED.source_hash, expires_at = EXCLUDED.expires_at, updated_at = NOW()`,
		s.SessionToken, s.SourceHash, s.ExpiresAt); err != nil {
		http.Error(w, "upsert failed", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusOK)
}

// PutMFPManualSession stores a session cookie the user pasted on /fix/myfitnesspal. It keeps the
// row's source_hash so the worker keeps using it (a row created here is marked "manual").
func (h *Handler) PutMFPManualSession(w http.ResponseWriter, r *http.Request) {
	var s MFPSession
	if err := json.NewDecoder(r.Body).Decode(&s); err != nil || s.SessionToken == "" || len(s.SessionToken) > 8192 {
		http.Error(w, "invalid JSON", http.StatusBadRequest)
		return
	}
	if _, err := h.db.Exec(r.Context(),
		`INSERT INTO mfp_session (id, session_token, source_hash, expires_at, updated_at)
		 VALUES (1, $1, 'manual', NULL, NOW())
		 ON CONFLICT (id) DO UPDATE SET session_token = EXCLUDED.session_token, expires_at = NULL, updated_at = NOW()`,
		s.SessionToken); err != nil {
		http.Error(w, "upsert failed", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusOK)
}

type MFPSyncStatus struct {
	State         string     `json:"state"`
	Message       string     `json:"message"`
	Days          int        `json:"days"`
	LastSuccessAt *time.Time `json:"last_success_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
}

// GetMFPSyncStatus returns the last MyFitnessPal sync result ({"state":"none"} before the first one).
func (h *Handler) GetMFPSyncStatus(w http.ResponseWriter, r *http.Request) {
	var s MFPSyncStatus
	err := h.db.QueryRow(r.Context(),
		`SELECT state, message, days, last_success_at, updated_at FROM mfp_sync_status WHERE id = 1`).
		Scan(&s.State, &s.Message, &s.Days, &s.LastSuccessAt, &s.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		writeJSON(w, map[string]string{"state": "none"})
		return
	}
	if err != nil {
		http.Error(w, "query failed", http.StatusInternalServerError)
		return
	}
	writeJSON(w, s)
}

// PutMFPSyncStatus stores the sync result. last_success_at moves forward only on state "done".
func (h *Handler) PutMFPSyncStatus(w http.ResponseWriter, r *http.Request) {
	var s MFPSyncStatus
	if err := json.NewDecoder(r.Body).Decode(&s); err != nil || !syncStates[s.State] {
		http.Error(w, "invalid status", http.StatusBadRequest)
		return
	}
	if len(s.Message) > 500 {
		s.Message = s.Message[:500]
	}
	if _, err := h.db.Exec(r.Context(),
		`INSERT INTO mfp_sync_status (id, state, message, days, last_success_at, updated_at)
		 VALUES (1, $1, $2, $3, CASE WHEN $1 = 'done' THEN NOW() END, NOW())
		 ON CONFLICT (id) DO UPDATE SET state = EXCLUDED.state, message = EXCLUDED.message,
		   days = CASE WHEN EXCLUDED.state = 'done' THEN EXCLUDED.days ELSE mfp_sync_status.days END,
		   last_success_at = COALESCE(EXCLUDED.last_success_at, mfp_sync_status.last_success_at),
		   updated_at = NOW()`,
		s.State, s.Message, s.Days); err != nil {
		http.Error(w, "upsert failed", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusOK)
}
