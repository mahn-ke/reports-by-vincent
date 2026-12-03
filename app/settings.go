package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// Profile settings are stored through the API (settings page) and fall back to the environment.
// They are cached in memory, refreshed on every page load by loadProfile, so code without a request
// at hand (engineConfig, RecommendationRun.Score in templates) sees the same value as the pages.
var profile struct {
	sync.RWMutex
	stored map[string]string
}

// profileSex is "male", "female" or "" (unknown): the stored setting, else PROFILE_SEX.
func profileSex() string {
	profile.RLock()
	v := profile.stored["sex"]
	profile.RUnlock()
	if v != "" {
		return v
	}
	return os.Getenv("PROFILE_SEX")
}

// profileSexSource says where profileSex comes from: "settings", "environment" or "".
func profileSexSource() string {
	profile.RLock()
	defer profile.RUnlock()
	switch {
	case profile.stored["sex"] != "":
		return "settings"
	case os.Getenv("PROFILE_SEX") != "":
		return "environment"
	}
	return ""
}

func (a *App) refreshProfile(ctx context.Context) {
	var s map[string]string
	if err := a.apiGet(ctx, "/internal/settings", &s); err != nil {
		slog.Warn("loading profile settings failed, keeping the cached ones", "err", err)
		return
	}
	profile.Lock()
	profile.stored = s
	profile.Unlock()
}

// loadProfile refreshes the cached profile settings before each page.
func (a *App) loadProfile(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a.refreshProfile(r.Context())
		next.ServeHTTP(w, r)
	})
}

type assistedOption struct {
	ID       int
	Name     string
	Selected bool
}

type settingsPageData struct {
	CSRF         string
	Assisted     []assistedOption // exercises you logged, the assisted ones first
	Sex          string
	SexSource    string
	EnvSex       string
	BodyweightKg float64
	Saved        bool
	Error        string
}

func (a *App) handleSettings(w http.ResponseWriter, r *http.Request) {
	var body []BodyMeasurement
	var exercises []WorkoutExercise
	a.apiGet(r.Context(), "/internal/body", &body)
	a.apiGet(r.Context(), "/internal/workout/exercises", &exercises)
	renderTemplate(w, "settings", settingsPageData{
		CSRF: a.csrfToken(w, r), Sex: profileSex(), SexSource: profileSexSource(), EnvSex: os.Getenv("PROFILE_SEX"),
		BodyweightKg: focusBodyweight(body), Saved: r.URL.Query().Get("saved") == "1",
		Assisted: assistedOptions(exercises, profileAssisted()),
	})
}

// assistedOptions lists the exercises for the assisted checkboxes: the assisted ones first, then by name.
func assistedOptions(exercises []WorkoutExercise, assisted map[int]bool) []assistedOption {
	out := make([]assistedOption, 0, len(exercises))
	for _, e := range exercises {
		out = append(out, assistedOption{ID: e.ID, Name: exerciseLabel(e, e.ID), Selected: assisted[e.ID]})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Selected != out[j].Selected {
			return out[i].Selected
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out
}

func (a *App) handleSettingsSave(w http.ResponseWriter, r *http.Request) {
	sex := r.FormValue("sex")
	if sex != "male" && sex != "female" && sex != "" {
		http.Error(w, "invalid sex", http.StatusBadRequest)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "invalid form", http.StatusBadRequest)
		return
	}
	var ids []int
	for _, v := range r.Form["assisted"] {
		id, err := strconv.Atoi(v)
		if err != nil || id <= 0 {
			http.Error(w, "invalid exercise", http.StatusBadRequest)
			return
		}
		ids = append(ids, id)
	}
	settings := map[string]string{"sex": sex, "assisted": formatAssisted(ids)}
	if err := a.apiPost(r.Context(), "/internal/settings", settings, nil); err != nil {
		slog.Error("saving settings failed", "err", err)
		http.Error(w, "saving failed", http.StatusBadGateway)
		return
	}
	a.refreshProfile(r.Context())
	http.Redirect(w, r, "/settings?saved=1", http.StatusSeeOther)
}
