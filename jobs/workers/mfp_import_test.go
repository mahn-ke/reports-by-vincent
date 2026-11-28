package workers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestMFPSnippetUsesWorkerReports(t *testing.T) {
	js := MFPSnippet("https://reports.test/fix/myfitnesspal/import", false)
	for _, r := range mfpReports {
		if !strings.Contains(js, `"`+r.report+`"`) {
			t.Errorf("snippet misses report %q", r.report)
		}
	}
	if strings.HasPrefix(js, "javascript:") {
		t.Error("snippet must not carry the javascript: prefix (Chrome strips it on paste)")
	}
	if !strings.Contains(js, `"https://reports.test/fix/myfitnesspal/import"`) {
		t.Error("snippet must navigate to the import URL")
	}
	test := MFPSnippet("https://reports.test/x", true)
	if !strings.Contains(test, `["Calories"]`) || strings.Contains(test, "location.href") {
		t.Errorf("test snippet must only fetch calories and not navigate: %s", test)
	}
}

func TestImportMFPMergesLikeWorker(t *testing.T) {
	var posted []nutritionEntry
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/internal/nutrition" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		json.NewDecoder(r.Body).Decode(&posted)
	}))
	defer api.Close()

	var payload MFPImport
	// Synthetic numbers; totals arrive as numbers or numeric strings like the real API.
	raw := `{"Calories":[["11/1",2100],["11/2","1950"]],"protein":[["11/1",150],["11/2",140.5]],
	         "carbs":[["11/1",200]],"fat":[["11/1",70]]}`
	if err := json.Unmarshal([]byte(raw), &payload); err != nil {
		t.Fatal(err)
	}
	n, err := ImportMFP(context.Background(), api.URL, payload, time.Date(2026, 11, 3, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 || len(posted) != 2 {
		t.Fatalf("days = %d, posted = %+v", n, posted)
	}
	if posted[0] != (nutritionEntry{Date: "2026-11-01", Calories: 2100, Carbs: 200, Fat: 70, Protein: 150}) {
		t.Errorf("day 1 = %+v", posted[0])
	}
	if posted[1].Calories != 1950 || posted[1].Protein != 140.5 {
		t.Errorf("day 2 = %+v", posted[1])
	}
}

func TestImportMFPRejectsForeignPayload(t *testing.T) {
	if _, err := ImportMFP(context.Background(), "http://unused", MFPImport{"steps": nil}, time.Now()); err == nil {
		t.Fatal("expected an error for a payload without MFP reports")
	}
}
