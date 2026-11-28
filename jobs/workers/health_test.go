package workers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mahn-ke/reports-by-vincent/jobs/notify"
)

// fakeStatusAPI mimics the API's source-status endpoints in memory.
type fakeStatusAPI struct {
	mu   sync.Mutex
	now  func() time.Time
	rows map[string]*sourceStatus
}

func newFakeStatusAPI(now func() time.Time) (*fakeStatusAPI, *httptest.Server) {
	f := &fakeStatusAPI{now: now, rows: map[string]*sourceStatus{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		path := strings.TrimPrefix(r.URL.Path, "/internal/source-status")
		switch {
		case r.Method == "GET" && path == "":
			var out []sourceStatus
			for _, s := range f.rows {
				out = append(out, *s)
			}
			json.NewEncoder(w).Encode(out)
		case r.Method == "POST" && strings.HasSuffix(path, "/notified"):
			t := f.now()
			f.rows[strings.TrimSuffix(strings.TrimPrefix(path, "/"), "/notified")].LastNotifiedAt = &t
		case r.Method == "POST":
			src := strings.TrimPrefix(path, "/")
			var in sourceStatus
			json.NewDecoder(r.Body).Decode(&in)
			row := f.rows[src]
			prev := ""
			if row == nil {
				row = &sourceStatus{Source: src, Since: f.now()}
				f.rows[src] = row
			} else {
				prev = row.State
				if row.State != in.State {
					row.Since = f.now()
				}
			}
			row.State, row.Reason, row.Message = in.State, in.Reason, in.Message
			if in.State == "ok" {
				t := f.now()
				row.LastSuccessAt = &t
			}
			out := *row
			out.PrevState = prev
			json.NewEncoder(w).Encode(out)
		}
	}))
	return f, srv
}

type recordingSender struct{ msgs []notify.Msg }

func (r *recordingSender) Send(_ context.Context, m notify.Msg) error {
	r.msgs = append(r.msgs, m)
	return nil
}

func TestSourceHealthNotificationPolicy(t *testing.T) {
	clock := time.Date(2026, 11, 1, 8, 0, 0, 0, time.UTC)
	now := func() time.Time { return clock }
	_, srv := newFakeStatusAPI(now)
	defer srv.Close()
	rec := &recordingSender{}
	h := &SourceHealth{APIBaseURL: srv.URL, AppBaseURL: "https://reports.test", Notifier: rec, Now: now}
	ctx := context.Background()

	h.OK(ctx, "myfitnesspal")
	if len(rec.msgs) != 0 {
		t.Fatalf("first OK must not notify, got %v", rec.msgs)
	}

	h.Fail(ctx, "myfitnesspal", ReasonSessionExpired, errors.New("expired"))
	if len(rec.msgs) != 1 || rec.msgs[0].ClickURL != "https://reports.test/fix/myfitnesspal" {
		t.Fatalf("session expiry must notify with fix link, got %+v", rec.msgs)
	}

	clock = clock.Add(2 * time.Hour)
	h.Fail(ctx, "myfitnesspal", ReasonSessionExpired, errors.New("expired"))
	if len(rec.msgs) != 1 {
		t.Fatalf("repeat within 24h must not notify, got %d", len(rec.msgs))
	}

	clock = clock.Add(23 * time.Hour)
	h.Fail(ctx, "myfitnesspal", ReasonSessionExpired, errors.New("expired"))
	if len(rec.msgs) != 2 {
		t.Fatalf("repeat after 24h must notify again, got %d", len(rec.msgs))
	}

	h.OK(ctx, "myfitnesspal")
	if len(rec.msgs) != 3 || rec.msgs[2].Priority > 3 {
		t.Fatalf("recovery after a notified problem must send a quiet all-clear, got %+v", rec.msgs)
	}
}

func TestSourceHealthTransientErrorsWaitThreeDays(t *testing.T) {
	clock := time.Date(2026, 11, 1, 8, 0, 0, 0, time.UTC)
	now := func() time.Time { return clock }
	_, srv := newFakeStatusAPI(now)
	defer srv.Close()
	rec := &recordingSender{}
	h := &SourceHealth{APIBaseURL: srv.URL, AppBaseURL: "https://reports.test", Notifier: rec, Now: now}
	ctx := context.Background()

	for i := 0; i < 3; i++ {
		h.Fail(ctx, "garmin", ReasonRateLimited, errors.New("429"))
		clock = clock.Add(24 * time.Hour)
	}
	if len(rec.msgs) != 0 {
		t.Fatalf("rate limiting must stay quiet for 3 days, got %d", len(rec.msgs))
	}
	h.Fail(ctx, "garmin", ReasonRateLimited, errors.New("429"))
	if len(rec.msgs) != 1 {
		t.Fatalf("rate limiting for 3 days must notify, got %d", len(rec.msgs))
	}
}

func TestSourceHealthStale(t *testing.T) {
	clock := time.Date(2026, 11, 1, 8, 0, 0, 0, time.UTC)
	now := func() time.Time { return clock }
	_, srv := newFakeStatusAPI(now)
	defer srv.Close()
	rec := &recordingSender{}
	h := &SourceHealth{APIBaseURL: srv.URL, AppBaseURL: "https://reports.test", Notifier: rec, Now: now}
	ctx := context.Background()

	h.OK(ctx, "fitx")
	clock = clock.Add(48 * time.Hour)
	h.CheckStale(ctx)
	if len(rec.msgs) != 0 {
		t.Fatalf("2 days without sync is not stale yet")
	}
	clock = clock.Add(25 * time.Hour)
	h.CheckStale(ctx)
	if len(rec.msgs) != 1 || !strings.Contains(rec.msgs[0].Title, "3 days") {
		t.Fatalf("expected a stale notification, got %+v", rec.msgs)
	}
}
