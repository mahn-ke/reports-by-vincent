package workers

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/riverqueue/river"
)

type MyFitnessPalArgs struct{}

func (MyFitnessPalArgs) Kind() string { return "myfitnesspal" }

const (
	mfpDefaultBaseURL = "https://www.myfitnesspal.com"
	mfpCookieName     = "__Secure-next-auth.session-token"
	mfpReportDays     = 90
)

// errMFPSessionExpired means the session cookie no longer logs in; retrying won't help.
var errMFPSessionExpired = errors.New("MyFitnessPal session expired — open /fix/myfitnesspal in reports to restore it")

// mfpManualSource marks a session the user pasted on /fix/myfitnesspal (not seeded from MFP_COOKIE).
const mfpManualSource = "manual"

// MyFitnessPalWorker syncs calories and macros per day from MyFitnessPal's nutrition reports.
//
// MFP logs in through NextAuth, whose session cookie lasts 30 days but is re-issued on every call to
// /api/auth/session. The worker seeds the session from MFP_COOKIE, then stores each re-issued cookie
// through the API and uses that from then on, so the daily run keeps the session alive. Setting a new
// MFP_COOKIE secret replaces the stored session.
type MyFitnessPalWorker struct {
	river.WorkerDefaults[MyFitnessPalArgs]
	MFPCookie  string
	APIBaseURL string
	MFPBaseURL string // defaults to https://www.myfitnesspal.com
	Health     *SourceHealth
}

func (w *MyFitnessPalWorker) mfpBase() string {
	if w.MFPBaseURL != "" {
		return strings.TrimRight(w.MFPBaseURL, "/")
	}
	return mfpDefaultBaseURL
}

func (w *MyFitnessPalWorker) Work(ctx context.Context, job *river.Job[MyFitnessPalArgs]) error {
	w.reportStatus(ctx, "running", "Fetching nutrition reports", 0)

	err := w.sync(ctx)
	if errors.Is(err, errMFPNoSession) {
		slog.Warn("no MyFitnessPal session (MFP_COOKIE unset, none pasted) — skipping MyFitnessPal job")
		w.reportStatus(ctx, "skipped", "No MyFitnessPal session: set MFP_COOKIE or paste one on /fix/myfitnesspal", 0)
		return nil
	}
	if errors.Is(err, errMFPSessionExpired) && w.Health.SucceededWithin(ctx, "myfitnesspal", mfpImportGrace) {
		// The data came in through the phone snippet recently; the server-side session is still
		// dead, but there is nothing for the user to do yet. CheckStale reminds them after 3 days.
		w.reportStatus(ctx, "skipped", "Server session expired; using the recent phone import", 0)
		return river.JobCancel(err)
	}
	if errors.Is(err, errMFPSessionExpired) {
		w.reportStatus(ctx, "failed", errMFPSessionExpired.Error(), 0)
		w.Health.Fail(ctx, "myfitnesspal", ReasonSessionExpired, err)
		return river.JobCancel(err) // retrying with the same cookie can't succeed
	}
	if err != nil {
		w.reportStatus(ctx, "failed", err.Error(), 0)
		w.Health.Fail(ctx, "myfitnesspal", ReasonError, err)
		return err
	}
	w.Health.OK(ctx, "myfitnesspal")
	return nil
}

var errMFPNoSession = errors.New("no MyFitnessPal session")

func (w *MyFitnessPalWorker) sync(ctx context.Context) error {
	token, err := w.sessionToken(ctx)
	if err != nil {
		return err
	}
	if token, err = w.refreshSession(ctx, token); err != nil {
		return err
	}

	entries, err := fetchMFPNutrition(ctx, w.mfpBase(), token)
	if err != nil {
		return fmt.Errorf("fetch MFP: %w", err)
	}
	slog.Info("MFP fetch complete", "entries", len(entries))
	if err := postNutrition(ctx, w.APIBaseURL, entries); err != nil {
		return err
	}
	w.reportStatus(ctx, "done", "", len(entries))
	return nil
}

// --- Session handling ---

type mfpStoredSession struct {
	SessionToken string     `json:"session_token"`
	SourceHash   string     `json:"source_hash"`
	ExpiresAt    *time.Time `json:"expires_at"`
}

func (w *MyFitnessPalWorker) sourceHash() string {
	sum := sha256.Sum256([]byte(w.MFPCookie))
	return hex.EncodeToString(sum[:])
}

// sessionToken returns the stored session if it was seeded from the current MFP_COOKIE or pasted by
// the user, else MFP_COOKIE. errMFPNoSession means there is neither.
func (w *MyFitnessPalWorker) sessionToken(ctx context.Context) (string, error) {
	token, err := w.storedOrSeed(ctx)
	if err == nil && token == "" {
		return "", errMFPNoSession
	}
	return token, err
}

func (w *MyFitnessPalWorker) storedOrSeed(ctx context.Context) (string, error) {
	req, _ := http.NewRequestWithContext(ctx, "GET", w.APIBaseURL+"/internal/mfp/session", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("load MFP session: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return w.MFPCookie, nil
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("load MFP session: API returned %d", resp.StatusCode)
	}
	var s mfpStoredSession
	if err := json.NewDecoder(resp.Body).Decode(&s); err != nil {
		return "", fmt.Errorf("load MFP session: %w", err)
	}
	if s.SourceHash == mfpManualSource && s.SessionToken != "" {
		return s.SessionToken, nil
	}
	if (s.SourceHash != w.sourceHash() && w.MFPCookie != "") || s.SessionToken == "" {
		slog.Info("MFP_COOKIE changed — replacing the stored MyFitnessPal session")
		return w.MFPCookie, nil
	}
	return s.SessionToken, nil
}

// refreshSession calls NextAuth's session endpoint, which re-issues the session cookie with a fresh
// expiry, and stores the new cookie. It returns the token to use for this run.
func (w *MyFitnessPalWorker) refreshSession(ctx context.Context, token string) (string, error) {
	req, _ := http.NewRequestWithContext(ctx, "GET", w.mfpBase()+"/api/auth/session", nil)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Cookie", mfpCookieName+"="+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("MFP session: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("MFP session endpoint returned %d", resp.StatusCode)
	}
	// A valid session has an expiry; an expired one comes back as {}.
	var sess struct {
		Expires string `json:"expires"`
	}
	if err := json.Unmarshal(body, &sess); err != nil || sess.Expires == "" {
		return "", errMFPSessionExpired
	}

	fresh, expires := token, (*time.Time)(nil)
	if t, err := time.Parse(time.RFC3339, sess.Expires); err == nil {
		expires = &t
	}
	for _, c := range resp.Cookies() {
		if c.Name == mfpCookieName && c.Value != "" {
			fresh = c.Value
			if !c.Expires.IsZero() {
				expires = &c.Expires
			}
		} else if strings.HasPrefix(c.Name, mfpCookieName+".") {
			// NextAuth splits cookies over 4 KB into .0, .1, …; MFP's has never needed that.
			slog.Warn("MFP returned a chunked session cookie, which is not supported — keeping the current one")
		}
	}

	stored := mfpStoredSession{SessionToken: fresh, SourceHash: w.sourceHash(), ExpiresAt: expires}
	payload, _ := json.Marshal(stored)
	preq, _ := http.NewRequestWithContext(ctx, "POST", w.APIBaseURL+"/internal/mfp/session", bytes.NewReader(payload))
	preq.Header.Set("Content-Type", "application/json")
	presp, err := http.DefaultClient.Do(preq)
	if err != nil {
		return "", fmt.Errorf("persist MFP session: %w", err)
	}
	presp.Body.Close()
	if presp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("persist MFP session: API returned %d", presp.StatusCode)
	}
	if fresh != token {
		slog.Info("MFP session renewed", "expires", expires)
	}
	return fresh, nil
}

// mfpImportGrace is how long a phone-snippet import counts as "synced" when the server-side
// session has expired.
const mfpImportGrace = 36 * time.Hour

func (w *MyFitnessPalWorker) reportStatus(ctx context.Context, state, message string, days int) {
	ReportMFPStatus(ctx, w.APIBaseURL, state, message, days)
}

// ReportMFPStatus updates the sync line shown on /nutrition.
func ReportMFPStatus(ctx context.Context, apiBase, state, message string, days int) {
	payload, _ := json.Marshal(map[string]any{"state": state, "message": message, "days": days})
	req, _ := http.NewRequestWithContext(ctx, "POST", apiBase+"/internal/mfp/sync-status", bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		slog.Warn("reporting MFP sync status failed", "err", err)
		return
	}
	resp.Body.Close()
}

// --- MFP report API ---

// mfpTotal accepts a report total sent as a number or as a numeric string.
type mfpTotal float64

func (t *mfpTotal) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	if s == "" || s == "null" {
		*t = 0
		return nil
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return fmt.Errorf("total %s: %w", b, err)
	}
	*t = mfpTotal(f)
	return nil
}

type mfpResult struct {
	Date  any      `json:"date"` // "M/D"
	Total mfpTotal `json:"total"`
}

type mfpReportResponse struct {
	Outcome struct {
		Results []mfpResult `json:"results"`
	} `json:"outcome"`
}

type nutritionEntry struct {
	Date     string  `json:"date"`
	Calories float64 `json:"calories"`
	Carbs    float64 `json:"carbs"`
	Fat      float64 `json:"fat"`
	Protein  float64 `json:"protein"`
}

// mfpReports maps each nutritionEntry field to MFP's report name.
var mfpReports = []struct{ key, report string }{
	{"calories", "Calories"},
	{"carbs", "carbs"},
	{"fat", "fat"},
	{"protein", "protein"},
}

func fetchMFPNutrition(ctx context.Context, base, token string) ([]nutritionEntry, error) {
	fetch := func(report string) ([]mfpResult, error) {
		url := fmt.Sprintf("%s/api/services/reports/results/nutrition/%s/%d?report_name=%s", base, report, mfpReportDays, report)
		req, _ := http.NewRequestWithContext(ctx, "GET", url, nil)
		req.Header.Set("Accept", "application/json, text/plain, */*")
		req.Header.Set("Cookie", mfpCookieName+"="+token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		// MFP answers an expired session with 401 or "Missing HTTP header: Authorization".
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden ||
			bytes.Contains(body, []byte("Missing HTTP header: Authorization")) {
			return nil, errMFPSessionExpired
		}
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("MFP status %d", resp.StatusCode)
		}
		var r mfpReportResponse
		if err := json.Unmarshal(body, &r); err != nil {
			return nil, err
		}
		return r.Outcome.Results, nil
	}

	results := make([][]mfpResult, len(mfpReports))
	errs := make([]error, len(mfpReports))
	var wg sync.WaitGroup
	for i, rep := range mfpReports {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i], errs[i] = fetch(rep.report)
		}()
	}
	wg.Wait()
	for i, rep := range mfpReports {
		if errs[i] != nil {
			return nil, fmt.Errorf("%s: %w", rep.key, errs[i])
		}
	}
	return mergeMFPSeries(results, time.Now()), nil
}

// mergeMFPSeries joins the per-report series (in mfpReports order) into one entry per day.
func mergeMFPSeries(series [][]mfpResult, now time.Time) []nutritionEntry {
	byDate := map[string]*nutritionEntry{}
	var order []string
	for i, results := range series {
		for _, item := range results {
			date := resolveMFPDate(fmt.Sprintf("%v", item.Date), now)
			if date == "" {
				continue
			}
			e := byDate[date]
			if e == nil {
				e = &nutritionEntry{Date: date}
				byDate[date] = e
				order = append(order, date)
			}
			v := float64(item.Total)
			switch mfpReports[i].key {
			case "calories":
				e.Calories = v
			case "carbs":
				e.Carbs = v
			case "fat":
				e.Fat = v
			case "protein":
				e.Protein = v
			}
		}
	}
	entries := make([]nutritionEntry, 0, len(order))
	for _, d := range order {
		entries = append(entries, *byDate[d])
	}
	return entries
}

// resolveMFPDate converts "M/D" (no year) to "YYYY-MM-DD".
// Dates that appear to be in the future are assigned the previous year.
func resolveMFPDate(raw string, now time.Time) string {
	raw = strings.TrimSpace(raw)
	parts := strings.Split(raw, "/")
	if len(parts) != 2 {
		return ""
	}
	month, err1 := strconv.Atoi(parts[0])
	day, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil {
		return ""
	}
	year := now.Year()
	if time.Date(year, time.Month(month), day, 0, 0, 0, 0, time.UTC).After(now) {
		year--
	}
	return fmt.Sprintf("%04d-%02d-%02d", year, month, day)
}

func postNutrition(ctx context.Context, apiBase string, entries []nutritionEntry) error {
	body, _ := json.Marshal(entries)
	req, _ := http.NewRequestWithContext(ctx, "POST", apiBase+"/internal/nutrition", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("API nutrition POST returned %d", resp.StatusCode)
	}
	return nil
}
