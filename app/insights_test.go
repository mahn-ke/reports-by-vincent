package main

import (
	"context"
	"html/template"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/gorilla/sessions"
	"github.com/mahn-ke/reports-by-vincent/app/recommend"
)

func TestSafeNext(t *testing.T) {
	cases := map[string]string{
		"/checkin/abc":         "/checkin/abc",
		"/insights/3?x=1":      "/insights/3?x=1",
		"//evil.example/x":     "/",
		"/\\evil.example":      "/",
		"https://evil.example": "/",
		"":                     "/",
	}
	for in, want := range cases {
		if got := safeNext(in); got != want {
			t.Errorf("safeNext(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestMFPCookieValue(t *testing.T) {
	cases := map[string]string{
		"  abc.def-ghi_jkl  ":                                     "abc.def-ghi_jkl",
		"__Secure-next-auth.session-token=abc.def; other=1":       "abc.def",
		"Cookie: x=1; __Secure-next-auth.session-token=abc%2Edef": "abc.def",
	}
	for in, want := range cases {
		if got := mfpCookieValue(in); got != want {
			t.Errorf("mfpCookieValue(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPhaseInputBlockAcrossDietBreak(t *testing.T) {
	d := func(day int) time.Time { return time.Date(2026, 9, day, 8, 0, 0, 0, time.UTC) }
	w := 84.0
	phases := []Phase{
		{Kind: "diet_break", StartedAt: d(29)},
		{Kind: "deficit", StartedAt: d(1), EndedAt: ptr(d(29)), StartWeightKg: &w},
		{Kind: "maintenance", StartedAt: time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC), EndedAt: ptr(d(1))},
	}
	p := phaseInput(phases)
	if p.Kind != "diet_break" || !p.BlockStartedAt.Equal(d(1)) || p.BlockStartWeightKg != 84 {
		t.Fatalf("phase = %+v", p)
	}
}

func TestPhaseInputPrevBlockWeeks(t *testing.T) {
	start := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	phases := []Phase{
		{Kind: "maintenance", StartedAt: start.AddDate(0, 0, 70)},
		{Kind: "deficit", StartedAt: start.AddDate(0, 0, 42), EndedAt: ptr(start.AddDate(0, 0, 70))},
		{Kind: "diet_break", StartedAt: start.AddDate(0, 0, 35), EndedAt: ptr(start.AddDate(0, 0, 42))},
		{Kind: "deficit", StartedAt: start, EndedAt: ptr(start.AddDate(0, 0, 35))},
	}
	if p := phaseInput(phases); p.Kind != "maintenance" || p.PrevBlockWeeks != 10 {
		t.Fatalf("phase = %+v, want maintenance after a 10-week block", p)
	}
	if p := phaseInput(nil); p.Kind != "" {
		t.Fatalf("no phases must give an unset phase, got %+v", p)
	}
}

func TestPlannedSessionsPerWeek(t *testing.T) {
	plan := []WorkoutPlanDay{{RoutineID: 1}, {RoutineID: 1}, {RoutineID: 1, IsRest: true}, {RoutineID: 1}}
	if got := plannedSessionsPerWeek(plan); got != 3 {
		t.Fatalf("got %v", got)
	}
}

func ptr[T any](v T) *T { return &v }

func TestRefsHTMLLinksReferences(t *testing.T) {
	got := string(refsHTML([]int{1, 16}))
	if !strings.Contains(got, `href="/help/references#ref-1"`) || !strings.Contains(got, `#ref-16"`) || !strings.Contains(got, "¹⁶") {
		t.Fatalf("refsHTML = %s", got)
	}
	if refsHTML(nil) != "" {
		t.Fatal("no refs must render nothing")
	}
}

func TestNewTemplatesRender(t *testing.T) {
	five := 3
	ci := Checkin{ID: "c1", MeasuredAt: time.Date(2026, 11, 20, 7, 0, 0, 0, time.UTC), Fatigue: &five}
	res := recommend.Evaluate(recommend.Input{Now: time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)}, recommend.DefaultConfig())
	res.Actions = append(res.Actions, recommend.Recommendation{ID: "D1", Category: "data", Lever: "data", Title: "Reconnect", Link: "/fix/wger"})
	res.Actions = append(res.Actions, recommend.Recommendation{ID: "P1", Lever: "phase", Title: "Take a diet break <b>", Detail: "d", Refs: []int{9}})
	run := &RecommendationRun{ID: 7, CreatedAt: time.Now(), EngineVersion: res.EngineVersion, Result: res}

	cases := []struct {
		name, want string
		data       any
	}{
		{"checkin", `name="fatigue" id="fatigue3" value="3" checked`, checkinPageData{CSRF: "tok", Checkin: ci, Scales: checkinScales(ci)}},
		{"insights", `Start it`, insightsPageData{CSRF: "tok", Run: run, Decisions: map[string]string{}, PhaseRecs: phaseForRec,
			Phases: []string{"deficit"}, Trend: template.JS(`[]`)}},
		{"insights", `(assumed`, insightsPageData{CSRF: "tok", Run: run, Decisions: map[string]string{}, PhaseUnset: true, Trend: template.JS(`[]`)}},
		{"insights", `No analysis yet`, insightsPageData{CSRF: "tok", Decisions: map[string]string{}, Trend: template.JS(`[]`)}},
		{"fix", `Copy snippet`, fixPageData{CSRF: "tok", Source: sources[1], Known: true, Snippet: "(()=>{})()",
			Status: SourceStatus{State: "needs_action", Reason: "session_expired"}, ReasonText: reasonTexts["session_expired"]}},
		{"fix", `Log in / send code`, fixPageData{CSRF: "tok", Source: sources[0]}},
		{"fix", `needs you`, fixPageData{CSRF: "tok", Rows: []fixRow{{Info: sources[2], Known: true, Status: SourceStatus{State: "needs_action"}}}}},
		{"mfpimport", `Reading the data`, fixPageData{CSRF: "tok"}},
		{"help", `>T8<`, helpPageData{Title: "All recommendations", Catalogue: recommend.Catalogue}},
		{"help", `id="ref-32"`, helpPageData{Title: "References", References: recommend.References}},
		{"dashboard", `Latest insight`, dashboardData{Insight: run}},
		{"dashboard", `/100 · `, dashboardData{Insight: run}},
		{"insights", `Where the points go`, insightsPageData{CSRF: "tok", Run: run, Decisions: map[string]string{}, Trend: template.JS(`[]`)}},
		{"insights", `<span class="fs-5 text-body-secondary">/100</span>`, insightsPageData{CSRF: "tok", Run: run, Decisions: map[string]string{}, Trend: template.JS(`[]`)}},
	}
	for _, c := range cases {
		rec := httptest.NewRecorder()
		renderTemplate(rec, c.name, c.data)
		body := rec.Body.String()
		if rec.Code != 200 || !strings.Contains(body, c.want) {
			t.Errorf("%s: missing %q (%d): %.300s", c.name, c.want, rec.Code, body)
		}
		if strings.Contains(body, "diet break <b>") {
			t.Errorf("%s: recommendation title not escaped", c.name)
		}
	}
}

func TestHelpArticlesRender(t *testing.T) {
	a := &App{}
	for _, art := range helpArticles() {
		req := httptest.NewRequest("GET", "/help/"+art.Slug, nil)
		rec := httptest.NewRecorder()
		a.handleHelp(rec, routeCtx(req, "slug", art.Slug))
		if rec.Code != 200 || !strings.Contains(rec.Body.String(), "<h1") {
			t.Errorf("%s: status %d", art.Slug, rec.Code)
		}
	}
	if len(helpArticles()) < 8 {
		t.Fatalf("expected the 8 help articles, got %d", len(helpArticles()))
	}
}

func TestCSRFRejectsPostWithoutToken(t *testing.T) {
	a := &App{store: sessions.NewCookieStore([]byte("0123456789abcdef0123456789abcdef"))}
	h := a.requireCSRF(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))

	// Get a session with a token.
	getRec := httptest.NewRecorder()
	tok := a.csrfToken(getRec, httptest.NewRequest("GET", "/", nil))
	cookie := getRec.Result().Cookies()[0]

	post := func(form url.Values) int {
		req := httptest.NewRequest("POST", "/x", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.AddCookie(cookie)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	if code := post(url.Values{}); code != http.StatusForbidden {
		t.Errorf("missing token: %d", code)
	}
	if code := post(url.Values{"csrf": {"wrong"}}); code != http.StatusForbidden {
		t.Errorf("wrong token: %d", code)
	}
	if code := post(url.Values{"csrf": {tok}}); code != 204 {
		t.Errorf("valid token: %d", code)
	}
}

// routeCtx sets a chi URL parameter on the request.
func routeCtx(r *http.Request, key, val string) *http.Request {
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add(key, val)
	return r.WithContext(context.WithValue(r.Context(), chi.RouteCtxKey, rctx))
}

func TestDataActionsHaveNoDecisionButtons(t *testing.T) {
	res := recommend.Result{Actions: []recommend.Recommendation{
		{ID: "D1", Category: "data", Lever: "data", Title: "Reconnect", Link: "/fix/wger"},
		{ID: "M1", Category: "macros", Lever: "protein", Title: "Eat more protein"},
	}}
	rec := httptest.NewRecorder()
	renderTemplate(rec, "insights", insightsPageData{CSRF: "t", Run: &RecommendationRun{ID: 1, Result: res},
		Decisions: map[string]string{}, Trend: template.JS(`[]`)})
	body := rec.Body.String()
	if strings.Contains(body, `name="rec_id" value="D1"`) || !strings.Contains(body, `name="rec_id" value="M1"`) {
		t.Fatal("D1 must have no I-did-this/Skip form, M1 must")
	}
}
