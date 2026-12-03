package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func setStoredProfile(t *testing.T, s map[string]string) {
	t.Helper()
	profile.Lock()
	old := profile.stored
	profile.stored = s
	profile.Unlock()
	t.Cleanup(func() {
		profile.Lock()
		profile.stored = old
		profile.Unlock()
	})
}

func TestProfileSexPrefersTheStoredSetting(t *testing.T) {
	t.Setenv("PROFILE_SEX", "male")
	setStoredProfile(t, nil)
	if profileSex() != "male" || profileSexSource() != "environment" {
		t.Errorf("without a stored setting: want the environment, got %q from %q", profileSex(), profileSexSource())
	}
	setStoredProfile(t, map[string]string{"sex": "female"})
	if profileSex() != "female" || profileSexSource() != "settings" {
		t.Errorf("stored: want female from settings, got %q from %q", profileSex(), profileSexSource())
	}
	if engineConfig().Sex != "female" {
		t.Errorf("the insights engine must use the same value, got %q", engineConfig().Sex)
	}
	t.Setenv("PROFILE_SEX", "")
	setStoredProfile(t, nil)
	if profileSex() != "" || profileSexSource() != "" {
		t.Errorf("nothing set: got %q from %q", profileSex(), profileSexSource())
	}
}

func TestRefreshProfileLoadsAndKeepsOnError(t *testing.T) {
	setStoredProfile(t, nil)
	answer := `{"sex":"female"}`
	status := http.StatusOK
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/internal/settings" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		w.WriteHeader(status)
		w.Write([]byte(answer))
	}))
	defer api.Close()
	a := &App{apiURL: api.URL}

	a.refreshProfile(t.Context())
	if profileSex() != "female" {
		t.Fatalf("want the stored female, got %q", profileSex())
	}
	status, answer = http.StatusInternalServerError, "boom"
	a.refreshProfile(t.Context())
	if profileSex() != "female" {
		t.Errorf("an API error must keep the cached value, got %q", profileSex())
	}
}

func TestSettingsPageRenders(t *testing.T) {
	for _, d := range []settingsPageData{
		{Sex: "female", SexSource: "settings", BodyweightKg: 70.4, Saved: true},
		{EnvSex: "male", Sex: "male", SexSource: "environment"},
		{},
	} {
		rec := httptest.NewRecorder()
		renderTemplate(rec, "settings", d)
		body := rec.Body.String()
		if !strings.Contains(body, "What the pages use now") {
			t.Fatalf("page did not render: %s", body)
		}
		switch d.SexSource {
		case "settings":
			if !strings.Contains(body, `<option value="female" selected>`) || !strings.Contains(body, "70.4 kg") {
				t.Errorf("stored female and bodyweight not shown:\n%s", body)
			}
		case "environment":
			if !strings.Contains(body, "deployment default (male)") || !strings.Contains(body, "no weigh-in yet") {
				t.Errorf("environment default not shown:\n%s", body)
			}
		default:
			if !strings.Contains(body, "not set") {
				t.Errorf("missing sex not shown:\n%s", body)
			}
		}
	}
}
