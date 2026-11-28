package workers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/riverqueue/river"
)

func TestGarminTriggersWeighInOnlyForNewRecentMeasurements(t *testing.T) {
	now := time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)
	fresh := now.Add(-2 * time.Hour)
	old := now.Add(-72 * time.Hour)

	garmin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("days") != "14" {
			t.Errorf("days = %q", r.URL.Query().Get("days"))
		}
		w.Write([]byte(`[{"measured_at":"x","weight":80}]`))
	}))
	defer garmin.Close()
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"inserted": []time.Time{old, fresh}})
	}))
	defer api.Close()

	var got []time.Time
	w := &GarminWorker{GarminURL: garmin.URL, APIBaseURL: api.URL, Now: func() time.Time { return now },
		OnWeighIn: func(_ context.Context, at time.Time) error { got = append(got, at); return nil }}
	if err := w.Work(context.Background(), &river.Job[GarminArgs]{Args: GarminArgs{Days: 14}}); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || !got[0].Equal(fresh) {
		t.Fatalf("weigh-ins = %v, want only %v", got, fresh)
	}
}

func TestGarminMapsLoginErrors(t *testing.T) {
	cases := []struct {
		status int
		reason string
	}{
		{http.StatusUnauthorized, ReasonBadCredentials},
		{http.StatusPreconditionRequired, ReasonMFARequired},
		{http.StatusTooManyRequests, ReasonRateLimited},
	}
	for _, c := range cases {
		garmin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(c.status)
			w.Write([]byte(`{"error":"synthetic"}`))
		}))
		w := &GarminWorker{GarminURL: garmin.URL}
		err := w.sync(context.Background(), 0)
		se, ok := err.(*sourceError)
		if !ok || se.reason != c.reason {
			t.Errorf("status %d: err = %v, want reason %s", c.status, err, c.reason)
		}
		garmin.Close()
	}
}

func TestNewWeighInArgsUsesLocalDay(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Skip("no tzdata")
	}
	// 23:30 UTC on Nov 19 is already Nov 20 in Berlin.
	a := NewWeighInArgs(time.Date(2026, 11, 19, 23, 30, 0, 0, time.UTC), berlin)
	if a.Day != "2026-11-20" {
		t.Fatalf("day = %s", a.Day)
	}
}
