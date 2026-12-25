package bi

import (
	"encoding/json"
	"testing"
)

func TestOverviewMatchesScopeAndWindow(t *testing.T) {
	scope := Scope{AllowedStoreIDs: []string{storeA, storeB}}
	r, err := Overview(Filters{Month: "2026-11", Period: "month"})
	if err != nil {
		t.Fatal(err)
	}
	ok := Result{
		OK: true, SchemaVersion: "1.0", Dataset: Realtime,
		Snapshot: Snapshot{
			Filters: AppliedFilters{Month: "2026-11", Period: "month", StoreIDs: []string{storeB, storeA}},
			Rows:    []json.RawMessage{}, Summary: json.RawMessage(`{"storeCount":0,"dr":0,"attain":null}`),
		},
	}
	if !ok.MatchesOverview(r, scope) {
		t.Fatal("valid empty result or different ordering was rejected")
	}
	for _, test := range []struct {
		name   string
		change func(*Result)
	}{
		{"missing store", func(v *Result) { v.Filters.StoreIDs = []string{storeA} }},
		{"duplicate store", func(v *Result) { v.Filters.StoreIDs = []string{storeA, storeA} }},
		{"different scope", func(v *Result) { v.Filters.StoreIDs = []string{storeA, "another"} }},
		{"different month", func(v *Result) { v.Filters.Month = "2026-10" }},
		{"different period", func(v *Result) { v.Filters.Period = "range" }},
		{"missing aggregate", func(v *Result) { v.Summary = json.RawMessage("null") }},
		{"row count mismatch", func(v *Result) { v.RowCount = 1 }},
		{"more stores than requested", func(v *Result) {
			v.Rows = make([]json.RawMessage, 3)
			v.RowCount = len(v.Rows)
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			unrelated := ok
			test.change(&unrelated)
			if unrelated.MatchesOverview(r, scope) {
				t.Fatal("unrelated response accepted")
			}
		})
	}
	request, err := Overview(Filters{Start: "2026-11-01", End: "2026-11-05", StoreIDs: storeB})
	if err != nil {
		t.Fatal(err)
	}
	ok.Filters = AppliedFilters{Start: "2026-11-01", End: "2026-11-05", StoreIDs: []string{storeB}}
	if !ok.MatchesOverview(request, scope) {
		t.Fatal("explicit selection rejected")
	}
	ok.Filters.End = "2026-11-06"
	if ok.MatchesOverview(request, scope) {
		t.Fatal("different range accepted")
	}
}
