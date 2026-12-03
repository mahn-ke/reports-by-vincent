package handlers

import (
	"encoding/json"
	"net/http"
)

// settingValues lists the settings that can be stored and their allowed values; "" removes one.
var settingValues = map[string]map[string]bool{
	"sex": {"male": true, "female": true, "": true},
}

// ListSettings returns the stored profile settings as an object.
func (h *Handler) ListSettings(w http.ResponseWriter, r *http.Request) {
	rows, err := h.db.Query(r.Context(), `SELECT key, value FROM profile_settings`)
	if err != nil {
		http.Error(w, "query failed", http.StatusInternalServerError)
		return
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			http.Error(w, "scan failed", http.StatusInternalServerError)
			return
		}
		out[k] = v
	}
	writeJSON(w, out)
}

// PutSettings stores the given settings; an empty value removes the setting.
func (h *Handler) PutSettings(w http.ResponseWriter, r *http.Request) {
	var in map[string]string
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		http.Error(w, "invalid JSON", http.StatusBadRequest)
		return
	}
	for k, v := range in {
		if allowed, ok := settingValues[k]; !ok || !allowed[v] {
			http.Error(w, "invalid setting "+k, http.StatusBadRequest)
			return
		}
	}
	for k, v := range in {
		var err error
		if v == "" {
			_, err = h.db.Exec(r.Context(), `DELETE FROM profile_settings WHERE key = $1`, k)
		} else {
			_, err = h.db.Exec(r.Context(),
				`INSERT INTO profile_settings (key, value) VALUES ($1, $2)
				 ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = NOW()`, k, v)
		}
		if err != nil {
			http.Error(w, "store failed", http.StatusInternalServerError)
			return
		}
	}
	w.WriteHeader(http.StatusOK)
}
