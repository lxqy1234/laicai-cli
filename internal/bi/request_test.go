package bi

import (
	"errors"
	"maps"
	"strings"
	"testing"

	"github.com/lxqy1234/laicai-cli/internal/version"
)

const (
	storeA = "00000000-0000-4000-8000-000000000001"
	storeB = "00000000-0000-4000-8000-000000000002"
)

func TestWireContract(t *testing.T) {
	schema := Schema()
	if schema.Method != "GET" || schema.URI() != "/openapi/ai-share/schema" || len(schema.Params) != 0 {
		t.Fatalf("unexpected schema request: %+v", schema)
	}
	headers := map[string]string{"X-BI-CLI-Client": "laicai-cli", "X-BI-CLI-Version": "1.4.0",
		"X-BI-CLI-Desktop-Version": version.CLI, "X-BI-CLI-Policy": "v1"}
	if !maps.Equal(schema.Headers, headers) {
		t.Fatal(schema.Headers)
	}
	for _, tc := range []struct {
		name    string
		filters Filters
		want    string
	}{
		{"server default", Filters{}, "dataset=realtime"},
		{"month", Filters{Month: "2026-11", Period: "month"}, "dataset=realtime&month=2026-11&period=month"},
		{"leap year", Filters{Start: "2024-01-01", End: "2024-12-31"}, "dataset=realtime&end=2024-12-31&start=2024-01-01"},
		{"single day", Filters{Start: "2024-02-29", End: "2024-02-29", Period: "range"}, "dataset=realtime&end=2024-02-29&period=range&start=2024-02-29"},
		{"merged stores", Filters{StoreIDs: storeB + ", " + storeA + "," + storeB}, "dataset=realtime&storeIds=" + storeB + "%2C" + storeA},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req, err := Overview(tc.filters)
			if err != nil {
				t.Fatal(err)
			}
			if req.Method != "GET" || req.URI() != "/openapi/ai-share/query?"+tc.want || !maps.Equal(req.Headers, headers) {
				t.Fatalf("unexpected query: %+v %s", req, req.URI())
			}
		})
	}
}

func TestInvalidFilters(t *testing.T) {
	for _, tc := range []struct {
		name string
		f    Filters
	}{
		{"month format", Filters{Month: "2026-1"}},
		{"impossible month", Filters{Month: "2026-13"}},
		{"mixed windows", Filters{Month: "2026-11", Start: "2026-11-01", End: "2026-11-02"}},
		{"missing start", Filters{End: "2026-11-30"}},
		{"missing end", Filters{Start: "2026-11-01"}},
		{"invalid day", Filters{Start: "2026-02-29", End: "2026-03-01"}},
		{"reversed", Filters{Start: "2026-11-02", End: "2026-11-01"}},
		{"367 days", Filters{Start: "2024-01-01", End: "2025-01-01"}},
		{"invalid period", Filters{Period: "quarter"}},
		{"empty store", Filters{StoreIDs: storeA + ","}},
		{"store name", Filters{StoreIDs: "示例甲店"}},
		{"wrong uuid variant", Filters{StoreIDs: "00000000-0000-4000-0000-000000000001"}},
		{"too many", Filters{StoreIDs: strings.Repeat(storeA+",", 1000) + storeB}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Overview(tc.f); err == nil {
				t.Fatal("accepted invalid query")
			}
		})
	}
}

func TestCheckOverviewRejectsPartialScopeAndRestrictedCatalog(t *testing.T) {
	cat := Catalog{OK: true, Datasets: []Dataset{{Dataset: Realtime, AllowedParams: []string{"storeIds"}}},
		Scope: Scope{AllowedStoreIDs: []string{storeA}}}
	for _, tc := range []struct {
		f    Filters
		want error
	}{
		{Filters{StoreIDs: storeA}, nil},
		{Filters{StoreIDs: storeA + "," + storeB}, ErrScope},
		{Filters{Month: "2026-11"}, ErrParam},
	} {
		r, err := Overview(tc.f)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := cat.CheckOverview(r); !errors.Is(err, tc.want) {
			t.Errorf("got %v, want %v", err, tc.want)
		}
	}
	r, _ := Overview(Filters{})
	cat.Scope = Scope{}
	if _, err := cat.CheckOverview(r); !errors.Is(err, ErrScope) {
		t.Fatalf("empty scope: %v", err)
	}
	cat.Datasets = nil
	if _, err := cat.CheckOverview(r); !errors.Is(err, ErrDataset) {
		t.Fatalf("no datasets: %v", err)
	}
}
