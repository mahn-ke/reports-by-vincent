package workers

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/mahn-ke/reports-by-vincent/jobs/notify"
	"github.com/riverqueue/river"
)

// WeighInArgs opens the wellness check-in for a weigh-in. Unique per local day.
type WeighInArgs struct {
	MeasuredAt time.Time `json:"measured_at"`
	Day        string    `json:"day" river:"unique"`
}

func (WeighInArgs) Kind() string { return "weigh_in" }

func (WeighInArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{UniqueOpts: river.UniqueOpts{ByArgs: true}}
}

// NewWeighInArgs assigns the measurement to its day in loc (the user's time zone).
func NewWeighInArgs(measuredAt time.Time, loc *time.Location) WeighInArgs {
	return WeighInArgs{MeasuredAt: measuredAt, Day: measuredAt.In(loc).Format("2006-01-02")}
}

// WeighInWorker creates the day's check-in and notifies the user with a link to it.
// The API allows one check-in per day, so a second weigh-in the same day stays quiet.
type WeighInWorker struct {
	river.WorkerDefaults[WeighInArgs]
	APIBaseURL string
	AppBaseURL string
	Notifier   notify.Sender
}

func (w *WeighInWorker) Work(ctx context.Context, job *river.Job[WeighInArgs]) error {
	body, _ := json.Marshal(job.Args)
	req, _ := http.NewRequestWithContext(ctx, "POST", w.APIBaseURL+"/internal/checkins", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("create check-in: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("create check-in: API returned %d", resp.StatusCode)
	}
	var out struct {
		ID      string `json:"id"`
		Created bool   `json:"created"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return fmt.Errorf("create check-in: %w", err)
	}
	if !out.Created || w.Notifier == nil {
		return nil
	}
	return w.Notifier.Send(ctx, notify.Msg{
		Title:    "⚖️ Weigh-in logged: 15-second check-in",
		Message:  "How recovered do you feel? Your answers decide whether anything should change.",
		Priority: 5,
		ClickURL: w.AppBaseURL + "/checkin/" + out.ID,
	})
}
