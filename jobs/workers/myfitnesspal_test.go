package workers

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeMFP serves NextAuth's session endpoint and the four nutrition reports. Only validToken logs in;
// each session call re-issues the cookie as rotatedToken.
func fakeMFP(t *testing.T, validTokens map[string]bool, rotatedToken string) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(mfpCookieName)
		ok := err == nil && validTokens[c.Value]
		switch {
		case r.URL.Path == "/api/auth/session":
			if !ok {
				io.WriteString(w, `{}`)
				return
			}
			http.SetCookie(w, &http.Cookie{Name: mfpCookieName, Value: rotatedToken, Expires: time.Now().Add(30 * 24 * time.Hour)})
			io.WriteString(w, `{"user":{},"expires":"2026-12-28T00:00:00.000Z"}`)
		case strings.HasPrefix(r.URL.Path, "/api/services/reports/results/nutrition/"):
			if !ok {
				w.WriteHeader(http.StatusBadRequest)
				io.WriteString(w, `Invalid request received: Missing HTTP header: Authorization`)
				return
			}
			// calories as numbers, macros as strings: MFP has sent both.
			if strings.Contains(r.URL.Path, "/Calories/") {
				io.WriteString(w, `{"outcome":{"results":[{"date":"11/26","total":2100},{"date":"11/27","total":1850.5}]}}`)
			} else {
				io.WriteString(w, `{"outcome":{"results":[{"date":"11/26","total":"100"},{"date":"11/27","total":"80.5"}]}}`)
			}
		default:
			t.Errorf("unexpected MFP request %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
}

// fakeAPI is a minimal stand-in for the reports API's internal MFP routes.
type fakeAPI struct {
	mu        sync.Mutex
	session   *mfpStoredSession
	statuses  []string
	nutrition []nutritionEntry
}

func (f *fakeAPI) server() *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		switch r.Method + " " + r.URL.Path {
		case "GET /internal/mfp/session":
			if f.session == nil {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			json.NewEncoder(w).Encode(f.session)
		case "POST /internal/mfp/session":
			var s mfpStoredSession
			json.NewDecoder(r.Body).Decode(&s)
			f.session = &s
		case "POST /internal/mfp/sync-status":
			var s struct{ State string }
			json.NewDecoder(r.Body).Decode(&s)
			f.statuses = append(f.statuses, s.State)
		case "POST /internal/nutrition":
			json.NewDecoder(r.Body).Decode(&f.nutrition)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
}

func TestMyFitnessPalRotatesSession(t *testing.T) {
	mfp := fakeMFP(t, map[string]bool{"seed-token": true, "rotated-token": true}, "rotated-token")
	defer mfp.Close()
	api := &fakeAPI{}
	apiSrv := api.server()
	defer apiSrv.Close()

	w := &MyFitnessPalWorker{MFPCookie: "seed-token", APIBaseURL: apiSrv.URL, MFPBaseURL: mfp.URL}
	if err := w.Work(context.Background(), nil); err != nil {
		t.Fatalf("first run: %v", err)
	}
	if api.session == nil || api.session.SessionToken != "rotated-token" {
		t.Fatalf("re-issued cookie not stored: %+v", api.session)
	}
	if len(api.nutrition) != 2 {
		t.Fatalf("want 2 days, got %+v", api.nutrition)
	}
	got := map[string]nutritionEntry{}
	for _, e := range api.nutrition {
		got[e.Date[5:]] = e
	}
	if e := got["11-27"]; e.Calories != 1850.5 || e.Protein != 80.5 || e.Carbs != 80.5 || e.Fat != 80.5 {
		t.Errorf("11/27 parsed wrong: %+v", e)
	}

	// Once the seed cookie dies, the stored one keeps working.
	mfp2 := fakeMFP(t, map[string]bool{"rotated-token": true}, "rotated-token")
	defer mfp2.Close()
	w.MFPBaseURL = mfp2.URL
	if err := w.Work(context.Background(), nil); err != nil {
		t.Fatalf("second run with stored session: %v", err)
	}
	if last := api.statuses[len(api.statuses)-1]; last != "done" {
		t.Errorf("last status %q, want done", last)
	}
}

func TestMyFitnessPalNewSecretReplacesStoredSession(t *testing.T) {
	mfp := fakeMFP(t, map[string]bool{"new-secret": true, "after-new-secret": true}, "after-new-secret")
	defer mfp.Close()
	api := &fakeAPI{session: &mfpStoredSession{SessionToken: "stale", SourceHash: "hash-of-old-secret"}}
	apiSrv := api.server()
	defer apiSrv.Close()

	w := &MyFitnessPalWorker{MFPCookie: "new-secret", APIBaseURL: apiSrv.URL, MFPBaseURL: mfp.URL}
	if err := w.Work(context.Background(), nil); err != nil {
		t.Fatalf("run: %v", err)
	}
	if api.session.SessionToken != "after-new-secret" || api.session.SourceHash != w.sourceHash() {
		t.Errorf("stored session not replaced: %+v", api.session)
	}
}

func TestMyFitnessPalExpiredSessionIsCancelled(t *testing.T) {
	mfp := fakeMFP(t, map[string]bool{}, "unused")
	defer mfp.Close()
	api := &fakeAPI{}
	apiSrv := api.server()
	defer apiSrv.Close()

	w := &MyFitnessPalWorker{MFPCookie: "expired", APIBaseURL: apiSrv.URL, MFPBaseURL: mfp.URL}
	err := w.Work(context.Background(), nil)
	if !errors.Is(err, errMFPSessionExpired) {
		t.Fatalf("want session-expired error, got %v", err)
	}
	if last := api.statuses[len(api.statuses)-1]; last != "failed" {
		t.Errorf("last status %q, want failed", last)
	}
	if api.session != nil {
		t.Errorf("expired session must not be stored: %+v", api.session)
	}
}

func TestResolveMFPDateRollsBackYear(t *testing.T) {
	now := time.Date(2026, 1, 5, 12, 0, 0, 0, time.UTC)
	if got := resolveMFPDate("12/30", now); got != "2025-12-30" {
		t.Errorf("12/30 in January = %s, want 2025-12-30", got)
	}
	if got := resolveMFPDate("1/5", now); got != "2026-01-05" {
		t.Errorf("1/5 = %s", got)
	}
}
