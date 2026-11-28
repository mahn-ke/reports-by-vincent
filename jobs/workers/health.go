package workers

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/mahn-ke/reports-by-vincent/jobs/notify"
	"github.com/riverqueue/river"
)

// Reasons a source can fail. The first four need the user; the others are retried and only
// reported when they persist.
const (
	ReasonSessionExpired = "session_expired"
	ReasonMFARequired    = "mfa_required"
	ReasonBadCredentials = "bad_credentials"
	ReasonReconnect      = "reconnect"
	ReasonRateLimited    = "rate_limited"
	ReasonStale          = "stale"
	ReasonError          = "error"
)

var userActionReasons = map[string]bool{
	ReasonSessionExpired: true, ReasonMFARequired: true, ReasonBadCredentials: true, ReasonReconnect: true,
}

var sourceNames = map[string]string{
	"garmin": "Garmin", "myfitnesspal": "MyFitnessPal", "wger": "wger", "fitx": "FitX",
}

const (
	renotifyAfter   = 24 * time.Hour
	persistentAfter = 72 * time.Hour // transient errors and missing data become worth a notification
)

// SourceHealth records each sync's outcome in source_status and notifies the user when a source
// needs them: right away for login problems, after 3 days for errors that retries might fix.
// While a problem lasts it re-notifies at most once a day.
type SourceHealth struct {
	APIBaseURL string
	AppBaseURL string // public URL of reports, for links in notifications
	Notifier   notify.Sender
	Now        func() time.Time
}

type sourceStatus struct {
	Source         string     `json:"source"`
	State          string     `json:"state"`
	Reason         string     `json:"reason"`
	Message        string     `json:"message"`
	Since          time.Time  `json:"since"`
	LastSuccessAt  *time.Time `json:"last_success_at"`
	LastNotifiedAt *time.Time `json:"last_notified_at"`
	PrevState      string     `json:"prev_state"`
}

func (h *SourceHealth) now() time.Time {
	if h.Now != nil {
		return h.Now()
	}
	return time.Now()
}

// OK records a successful sync and, if the user was told about a problem, that it is solved.
func (h *SourceHealth) OK(ctx context.Context, source string) {
	if h == nil {
		return
	}
	st, err := h.put(ctx, source, "ok", "", "")
	if err != nil {
		slog.Warn("recording source status failed", "source", source, "err", err)
		return
	}
	if st.PrevState != "" && st.PrevState != "ok" && st.LastNotifiedAt != nil {
		h.send(ctx, source, notify.Msg{
			Title:    "✅ " + sourceNames[source] + " is syncing again",
			Message:  "No action needed.",
			Priority: 2,
		})
	}
}

// Fail records a failed sync and notifies when the policy says so.
func (h *SourceHealth) Fail(ctx context.Context, source, reason string, cause error) {
	if h == nil {
		return
	}
	state := "error"
	if userActionReasons[reason] {
		state = "needs_action"
	}
	msg := ""
	if cause != nil {
		msg = cause.Error()
	}
	st, err := h.put(ctx, source, state, reason, msg)
	if err != nil {
		slog.Warn("recording source status failed", "source", source, "err", err)
		return
	}
	if h.shouldNotify(st) {
		h.send(ctx, source, h.message(source, reason))
	}
}

// CheckStale notifies about sources that have not synced successfully for 3 days although no
// sync reported a failure (e.g. a job that keeps crashing or never runs).
func (h *SourceHealth) CheckStale(ctx context.Context) {
	all, err := h.list(ctx)
	if err != nil {
		slog.Warn("loading source status failed", "err", err)
		return
	}
	for _, s := range all {
		if s.State != "ok" || s.LastSuccessAt == nil || h.now().Sub(*s.LastSuccessAt) < persistentAfter {
			continue
		}
		h.Fail(ctx, s.Source, ReasonStale, fmt.Errorf("no successful sync since %s", s.LastSuccessAt.Format("2 Jan 15:04")))
	}
}

// SucceededWithin reports whether the source had a successful sync (or manual import) within d.
func (h *SourceHealth) SucceededWithin(ctx context.Context, source string, d time.Duration) bool {
	if h == nil {
		return false
	}
	all, err := h.list(ctx)
	if err != nil {
		return false
	}
	for _, s := range all {
		if s.Source == source {
			return s.LastSuccessAt != nil && h.now().Sub(*s.LastSuccessAt) < d
		}
	}
	return false
}

func (h *SourceHealth) list(ctx context.Context) ([]sourceStatus, error) {
	req, _ := http.NewRequestWithContext(ctx, "GET", h.APIBaseURL+"/internal/source-status", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("source status: HTTP %d", resp.StatusCode)
	}
	var all []sourceStatus
	err = json.NewDecoder(resp.Body).Decode(&all)
	return all, err
}

func (h *SourceHealth) shouldNotify(st sourceStatus) bool {
	recent := st.LastNotifiedAt != nil && h.now().Sub(*st.LastNotifiedAt) < renotifyAfter
	if st.State == "needs_action" {
		// A new problem always notifies; a lasting one once a day.
		return st.PrevState != "needs_action" || !recent
	}
	if st.Reason == ReasonStale {
		return !recent
	}
	return h.now().Sub(st.Since) >= persistentAfter && !recent
}

func (h *SourceHealth) message(source, reason string) notify.Msg {
	name := sourceNames[source]
	if name == "" {
		name = source
	}
	m := notify.Msg{Priority: 6, ClickURL: h.AppBaseURL + "/fix/" + source}
	switch reason {
	case ReasonSessionExpired:
		m.Title = "🔑 " + name + ": log in again"
		m.Message = "The " + name + " session expired, so nutrition data stopped syncing. Tap to restore it (about a minute)."
	case ReasonMFARequired:
		m.Title = "🔑 " + name + ": enter your MFA code"
		m.Message = name + " asks for a one-time code before reports can sync again. Tap to enter it."
	case ReasonBadCredentials:
		m.Title = "🔑 " + name + ": login rejected"
		m.Message = name + " rejected the stored login (password changed?). Tap for how to fix it."
	case ReasonReconnect:
		m.Title = "🔌 Reconnect " + name
		m.Message = "reports lost access to " + name + ". Tap to reconnect."
	case ReasonStale:
		m.Priority = 4
		m.Title = "⏳ " + name + " hasn't synced for 3 days"
		m.Message = "Nothing failed loudly, but no new data arrived. Tap for troubleshooting."
	default:
		m.Priority = 4
		m.Title = "⚠️ " + name + " sync keeps failing"
		m.Message = name + " has been failing for 3 days. Tap for details."
	}
	return m
}

func (h *SourceHealth) send(ctx context.Context, source string, m notify.Msg) {
	if h.Notifier == nil {
		return
	}
	if err := h.Notifier.Send(ctx, m); err != nil {
		slog.Warn("sending notification failed", "source", source, "err", err)
		return
	}
	req, _ := http.NewRequestWithContext(ctx, "POST", h.APIBaseURL+"/internal/source-status/"+source+"/notified", nil)
	if resp, err := http.DefaultClient.Do(req); err == nil {
		resp.Body.Close()
	}
}

func (h *SourceHealth) put(ctx context.Context, source, state, reason, message string) (sourceStatus, error) {
	var st sourceStatus
	body, _ := json.Marshal(map[string]string{"state": state, "reason": reason, "message": message})
	req, _ := http.NewRequestWithContext(ctx, "POST", h.APIBaseURL+"/internal/source-status/"+source, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return st, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return st, fmt.Errorf("API returned %d", resp.StatusCode)
	}
	return st, json.NewDecoder(resp.Body).Decode(&st)
}

// SourceHealthArgs runs CheckStale periodically.
type SourceHealthArgs struct{}

func (SourceHealthArgs) Kind() string { return "source_health" }

type SourceHealthWorker struct {
	river.WorkerDefaults[SourceHealthArgs]
	Health *SourceHealth
}

func (w *SourceHealthWorker) Work(ctx context.Context, _ *river.Job[SourceHealthArgs]) error {
	w.Health.CheckStale(ctx)
	return nil
}
