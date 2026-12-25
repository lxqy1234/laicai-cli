package demo

import (
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/lxqy1234/laicai-cli/internal/bi"
)

func TestDemoResponsesPreserveBISummaries(t *testing.T) {
	d, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	schema := d.Schema
	ds, err := schema.Lookup(bi.Realtime)
	if err != nil || !slices.Equal(ds.AllowedParams, []string{"storeIds", "month", "start", "end", "period"}) || ds.Dictionary["da"] == "" || schema.SchemaVersion != "1.0" {
		t.Fatalf("unexpected catalog: %+v", schema)
	}
	ids := schema.Scope.AllowedStoreIDs
	if len(ids) != 2 || schema.Scope.StoreCount != 2 || len(d.Cases) != 3 {
		t.Fatal("expected two synthetic stores and three scope snapshots")
	}
	for _, tt := range []struct {
		name, selection     string
		count               int
		revenue, efficiency float64
		attain              any
	}{
		{"all", "", 2, 252000, 540, float64(90)},
		{"reverse", ids[1] + "," + ids[0], 2, 252000, 540, float64(90)},
		{"a", ids[0], 1, 144000, 480, float64(90)},
		{"b", ids[1], 1, 108000, 600, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			req, err := bi.Overview(bi.Filters{StoreIDs: tt.selection})
			if err != nil {
				t.Fatal(err)
			}
			got, err := d.Query(req)
			if err != nil {
				t.Fatal(err)
			}
			if !got.OK || got.Truncated || got.RowCount != tt.count || len(got.Rows) != tt.count || got.Filters.Month != Month {
				t.Fatalf("unexpected scope for %s", tt.name)
			}
			var s map[string]any
			if err := json.Unmarshal(got.Summary, &s); err != nil {
				t.Fatal(err)
			}
			_, present := s["attain"]
			if !present || s["attain"] != tt.attain || s["da"] != tt.revenue || s["efficiency"] != tt.efficiency {
				t.Fatalf("wrong summary: %+v", s)
			}
		})
	}
}

func TestReplayRequiresAnExactWindow(t *testing.T) {
	d, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	req, _ := bi.Overview(bi.Filters{Start: "2026-11-01", End: "2026-11-30", Period: "range"})
	got, err := d.Query(req)
	if err != nil || got.Filters.Month != "" || got.Filters.Start != "2026-11-01" || got.Filters.End != "2026-11-30" || got.Filters.Period != "range" {
		t.Fatalf("range: %+v, %v", got.Filters, err)
	}
	for _, q := range []bi.Filters{{Month: "2026-12"}, {Start: "2026-11-01", End: "2026-11-29"}} {
		req, err := bi.Overview(q)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = d.Query(req); !errors.Is(err, ErrWindow) {
			t.Fatalf("unexpected replay for %v: %v", q, err)
		}
	}
	if d.Cases[0].Filters.Month != Month {
		t.Fatal("changed source fixture")
	}
}
