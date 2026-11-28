package workers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/riverqueue/river"
)

// GarminArgs fetches body composition. Days limits the window (0 = full 5-year backfill);
// the hourly poll uses a short window so new weigh-ins show up quickly.
type GarminArgs struct {
	Days int `json:"days,omitempty"`
}

func (GarminArgs) Kind() string { return "garmin" }

// weighInMaxAge stops the backfill (or a late sync) from opening check-ins for old weigh-ins.
const weighInMaxAge = 36 * time.Hour

type GarminWorker struct {
	river.WorkerDefaults[GarminArgs]
	GarminURL  string // http://garmin:8080
	APIBaseURL string
	Health     *SourceHealth
	// OnWeighIn is called with the newest measurement that is new and recent (may be nil).
	OnWeighIn func(ctx context.Context, measuredAt time.Time) error
	Now       func() time.Time
}

type garminError struct {
	Error string `json:"error"`
	Code  string `json:"code"`
}

func (w *GarminWorker) Work(ctx context.Context, job *river.Job[GarminArgs]) error {
	err := w.sync(ctx, job.Args.Days)
	var reasonErr *sourceError
	switch {
	case errors.Is(err, errGarminNotConfigured):
		slog.Warn("Garmin not configured (no GARMIN_EMAIL/GARMIN_PASSWORD and no stored login) — skipping")
		return nil
	case errors.As(err, &reasonErr):
		w.Health.Fail(ctx, "garmin", reasonErr.reason, err)
		if userActionReasons[reasonErr.reason] {
			return river.JobCancel(err) // retrying can't fix a login that needs the user
		}
		return err
	case err != nil:
		w.Health.Fail(ctx, "garmin", ReasonError, err)
		return err
	}
	w.Health.OK(ctx, "garmin")
	return nil
}

var errGarminNotConfigured = errors.New("garmin not configured")

// sourceError carries a SourceHealth reason.
type sourceError struct {
	reason string
	msg    string
}

func (e *sourceError) Error() string { return e.msg }

func (w *GarminWorker) sync(ctx context.Context, days int) error {
	url := w.GarminURL + "/fetch"
	if days > 0 {
		url += fmt.Sprintf("?days=%d", days)
	}
	req, _ := http.NewRequestWithContext(ctx, "GET", url, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("garmin fetch: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("read garmin response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		var ge garminError
		json.Unmarshal(body, &ge)
		msg := fmt.Sprintf("garmin container returned %d: %s", resp.StatusCode, ge.Error)
		switch resp.StatusCode {
		case http.StatusServiceUnavailable:
			return errGarminNotConfigured
		case http.StatusUnauthorized:
			return &sourceError{ReasonBadCredentials, msg}
		case http.StatusPreconditionRequired:
			return &sourceError{ReasonMFARequired, msg}
		case http.StatusTooManyRequests:
			return &sourceError{ReasonRateLimited, msg}
		}
		return errors.New(msg)
	}

	// Validate that response is a JSON array before forwarding.
	var check []json.RawMessage
	if err := json.Unmarshal(body, &check); err != nil {
		return fmt.Errorf("unexpected garmin response format: %w", err)
	}
	if len(check) == 0 {
		slog.Info("Garmin returned no measurements")
		return nil
	}

	req2, _ := http.NewRequestWithContext(ctx, "POST", w.APIBaseURL+"/internal/body", bytes.NewReader(body))
	req2.Header.Set("Content-Type", "application/json")
	resp2, err := http.DefaultClient.Do(req2)
	if err != nil {
		return fmt.Errorf("post to API: %w", err)
	}
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK {
		return fmt.Errorf("API body POST returned %d", resp2.StatusCode)
	}
	var result struct {
		Inserted []time.Time `json:"inserted"`
	}
	json.NewDecoder(resp2.Body).Decode(&result)
	slog.Info("Garmin measurements submitted", "count", len(check), "new", len(result.Inserted))

	if newest := w.newestRecent(result.Inserted); newest != nil && w.OnWeighIn != nil {
		if err := w.OnWeighIn(ctx, *newest); err != nil {
			slog.Warn("starting weigh-in check-in failed", "err", err)
		}
	}
	return nil
}

func (w *GarminWorker) newestRecent(inserted []time.Time) *time.Time {
	now := time.Now()
	if w.Now != nil {
		now = w.Now()
	}
	var newest *time.Time
	for i, t := range inserted {
		if now.Sub(t) > weighInMaxAge || t.After(now.Add(time.Hour)) {
			continue
		}
		if newest == nil || t.After(*newest) {
			newest = &inserted[i]
		}
	}
	return newest
}
