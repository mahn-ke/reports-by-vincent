package workers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// The phone snippet: the user pastes it after "javascript:" in the address bar while on
// myfitnesspal.com. It runs in MFP's page, so the browser sends the (HttpOnly) session cookie
// with the same report requests the worker makes, then hands the compacted results to reports
// through a top-level navigation (URL fragment), which MFP's connect-src CSP can't block and
// which never reaches any server log. reports shows a preview and imports on a tap.

// MFPImport is the snippet's payload: report name → [[date "M/D", total], …].
type MFPImport map[string][][2]json.RawMessage

// MFPSnippet returns the JavaScript (without the "javascript:" prefix) that fetches the reports
// and navigates to importURL. With test=true it only fetches calories and shows the day count in
// the tab title, to check that MFP lets the snippet run at all.
func MFPSnippet(importURL string, test bool) string {
	names := make([]string, len(mfpReports))
	for i, r := range mfpReports {
		names[i] = r.report
	}
	if test {
		names = names[:1]
	}
	reports, _ := json.Marshal(names)
	target, _ := json.Marshal(importURL)
	finish := `location.href=T+'#d='+encodeURIComponent(JSON.stringify(o))`
	if test {
		finish = `document.title='reports OK: '+o[R[0]].length+' days';alert(document.title)`
	}
	return strings.Join([]string{
		`(async()=>{const R=`, string(reports), `,D=`, fmt.Sprint(mfpReportDays), `,T=`, string(target), `;`,
		`if(!/(^|\.)myfitnesspal\.com$/.test(location.hostname)){alert('Open www.myfitnesspal.com (logged in) first, then run this again.');return}`,
		`document.title='Fetching MyFitnessPal reports…';`,
		`try{const o={};for(const r of R){`,
		`const s=await fetch('/api/services/reports/results/nutrition/'+r+'/'+D+'?report_name='+r,{credentials:'include',headers:{accept:'application/json'}});`,
		`if(!s.ok)throw new Error(r+': HTTP '+s.status+(s.status==401?' (log in on MyFitnessPal first)':''));`,
		`const j=await s.json();o[r]=((j.outcome||{}).results||[]).map(x=>[x.date,x.total])}`,
		finish,
		`}catch(e){alert('reports: import failed: '+e.message)}})()`,
	}, "")
}

// ImportMFP merges a snippet payload exactly like a worker run (same "higher kcal wins" upsert)
// and returns the number of days imported.
func ImportMFP(ctx context.Context, apiBase string, payload MFPImport, now time.Time) (int, error) {
	series := make([][]mfpResult, len(mfpReports))
	found := false
	for i, r := range mfpReports {
		rows, ok := payload[r.report]
		if !ok {
			continue
		}
		found = true
		for _, row := range rows {
			var date any
			var total mfpTotal
			if err := json.Unmarshal(row[0], &date); err != nil {
				return 0, fmt.Errorf("%s date: %w", r.report, err)
			}
			if err := json.Unmarshal(row[1], &total); err != nil {
				return 0, fmt.Errorf("%s total: %w", r.report, err)
			}
			series[i] = append(series[i], mfpResult{Date: date, Total: total})
		}
	}
	if !found {
		return 0, errors.New("payload contains no MyFitnessPal reports")
	}
	entries := mergeMFPSeries(series, now)
	if len(entries) == 0 {
		return 0, nil
	}
	if err := postNutrition(ctx, apiBase, entries); err != nil {
		return 0, err
	}
	return len(entries), nil
}
