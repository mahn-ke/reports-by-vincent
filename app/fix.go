package main

import (
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
)

// Fix pages: where a "source needs you" notification lands. Each shows the source's status and
// the quickest way to repair it inside reports, with a link to the matching help article.

type SourceStatus struct {
	Source         string     `json:"source"`
	State          string     `json:"state"`
	Reason         string     `json:"reason"`
	Message        string     `json:"message"`
	Since          time.Time  `json:"since"`
	LastSuccessAt  *time.Time `json:"last_success_at"`
	LastNotifiedAt *time.Time `json:"last_notified_at"`
}

type sourceInfo struct {
	Key, Name, Help, Data string
}

var sources = []sourceInfo{
	{"garmin", "Garmin", "garmin-login", "weight & body composition"},
	{"myfitnesspal", "MyFitnessPal", "myfitnesspal-session", "calories & macros"},
	{"wger", "wger", "wger-reconnect", "workouts"},
	{"fitx", "FitX", "fitx-password", "gym check-ins"},
}

func sourceByKey(key string) (sourceInfo, bool) {
	for _, s := range sources {
		if s.Key == key {
			return s, true
		}
	}
	return sourceInfo{}, false
}

func (a *App) sourceStatuses(r *http.Request) map[string]SourceStatus {
	var list []SourceStatus
	if err := a.apiGet(r.Context(), "/internal/source-status", &list); err != nil {
		slog.Warn("loading source status failed", "err", err)
	}
	out := map[string]SourceStatus{}
	for _, s := range list {
		out[s.Source] = s
	}
	return out
}

type fixRow struct {
	Info   sourceInfo
	Status SourceStatus
	Known  bool
}

type fixPageData struct {
	CSRF       string
	Rows       []fixRow // index page
	Source     sourceInfo
	Status     SourceStatus
	Known      bool
	Flash      string
	Snippet    string // MFP phone snippet
	TestSnip   string // MFP spike snippet
	WgerOAuth  bool
	ReasonText string
}

var reasonTexts = map[string]string{
	"session_expired": "The login session expired.",
	"mfa_required":    "Garmin wants a one-time code (MFA).",
	"bad_credentials": "The stored login was rejected.",
	"reconnect":       "reports lost access and needs to be reconnected.",
	"rate_limited":    "The service is rate-limiting requests.",
	"stale":           "No successful sync for 3 days.",
	"error":           "Syncing keeps failing.",
}

func (a *App) handleFixIndex(w http.ResponseWriter, r *http.Request) {
	statuses := a.sourceStatuses(r)
	data := fixPageData{CSRF: a.csrfToken(w, r)}
	for _, s := range sources {
		st, ok := statuses[s.Key]
		data.Rows = append(data.Rows, fixRow{Info: s, Status: st, Known: ok})
	}
	renderTemplate(w, "fix", data)
}

func (a *App) handleFix(w http.ResponseWriter, r *http.Request) {
	info, ok := sourceByKey(chi.URLParam(r, "source"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	st, known := a.sourceStatuses(r)[info.Key]
	data := fixPageData{
		CSRF: a.csrfToken(w, r), Source: info, Status: st, Known: known,
		Flash: r.URL.Query().Get("ok"), WgerOAuth: a.wgerOAuth != nil, ReasonText: reasonTexts[st.Reason],
	}
	if info.Key == "myfitnesspal" {
		data.Snippet = a.jobsText(r, "/snippet/myfitnesspal")
		data.TestSnip = a.jobsText(r, "/snippet/myfitnesspal?test=1")
	}
	renderTemplate(w, "fix", data)
}

func (a *App) jobsText(r *http.Request, path string) string {
	req, _ := http.NewRequestWithContext(r.Context(), "GET", a.jobsURL+path, nil)
	resp, err := internalClient.Do(req)
	if err != nil {
		slog.Warn("jobs request failed", "path", path, "err", err)
		return ""
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode != http.StatusOK {
		return ""
	}
	return string(b)
}

// mfpCookieValue accepts the bare value or a pasted "name=value" / cookie header line.
func mfpCookieValue(raw string) string {
	raw = strings.TrimSpace(raw)
	const name = "__Secure-next-auth.session-token="
	if i := strings.Index(raw, name); i >= 0 {
		raw = raw[i+len(name):]
		if j := strings.IndexByte(raw, ';'); j >= 0 {
			raw = raw[:j]
		}
	}
	if v, err := url.QueryUnescape(raw); err == nil && !strings.ContainsAny(v, " \t\n") {
		raw = v
	}
	return strings.TrimSpace(raw)
}

// handleMFPCookie stores a pasted session cookie and starts a sync.
func (a *App) handleMFPCookie(w http.ResponseWriter, r *http.Request) {
	token := mfpCookieValue(r.FormValue("cookie"))
	if len(token) < 20 || strings.ContainsAny(token, " \t\r\n;") {
		http.Redirect(w, r, "/fix/myfitnesspal?ok=badcookie", http.StatusFound)
		return
	}
	if err := a.apiPost(r.Context(), "/internal/mfp/session/manual", map[string]string{"session_token": token}, nil); err != nil {
		slog.Warn("storing MFP session failed", "err", err)
		http.Redirect(w, r, "/fix/myfitnesspal?ok=error", http.StatusFound)
		return
	}
	if err := postJSONTo(r.Context(), a.jobsURL+"/trigger/myfitnesspal", nil, nil); err != nil {
		slog.Warn("triggering MFP sync failed", "err", err)
	}
	http.Redirect(w, r, "/fix/myfitnesspal?ok=cookie", http.StatusFound)
}

// handleMFPImportPage receives the snippet's data in the URL fragment (read by JS on the page).
func (a *App) handleMFPImportPage(w http.ResponseWriter, r *http.Request) {
	renderTemplate(w, "mfpimport", fixPageData{CSRF: a.csrfToken(w, r)})
}

func (a *App) handleMFPImport(w http.ResponseWriter, r *http.Request) {
	proxyJSON(w, r, a.jobsURL+"/import/myfitnesspal", 2<<20)
}

func (a *App) handleGarminLogin(w http.ResponseWriter, r *http.Request) {
	proxyJSON(w, r, a.jobsURL+"/garmin/login", 8<<10)
}
