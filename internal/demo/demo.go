// Package demo replays synthetic, fixed BI responses. It never calculates metrics.
package demo

import (
	_ "embed"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/lxqy1234/laicai-cli/internal/bi"
)

const Month = "2026-11"

var ErrWindow = errors.New("离线样例只包含 2026-11 整月，其他日期请用 --dry-run 预览请求")

//go:embed testdata/realtime.json
var fixture []byte

type Data struct {
	Schema bi.Catalog    `json:"schema"`
	Cases  []bi.Snapshot `json:"cases"`
}

func Load() (Data, error) {
	var data Data
	err := json.Unmarshal(fixture, &data)
	return data, err
}

func (d Data) Query(r bi.Request) (bi.Result, error) {
	dataset, err := d.Schema.CheckOverview(r)
	if err != nil {
		return bi.Result{}, err
	}
	q := r.Params
	if (q["month"] != "" && q["month"] != Month) ||
		(q["start"] != "" && (q["start"] != Month+"-01" || q["end"] != Month+"-30")) {
		return bi.Result{}, ErrWindow
	}

	// Order of requested store IDs does not change the BI aggregate.
	ids := d.Schema.Scope.AllowedStoreIDs
	if raw := q["storeIds"]; raw != "" {
		ids = strings.Split(raw, ",")
	}
	for _, s := range d.Cases {
		if s.Filters.Month != Month || !sameStores(s.Filters.StoreIDs, ids) {
			continue
		}
		// The realtime endpoint aggregates the full window for every period value.
		s.Filters.StoreIDs = ids
		s.Filters.Period = q["period"]
		if q["start"] != "" {
			s.Filters.Month = ""
			s.Filters.Start, s.Filters.End = q["start"], q["end"]
		}
		return bi.Result{
			OK: true, SchemaVersion: d.Schema.SchemaVersion, Dataset: dataset.Dataset, Label: d.Schema.Label,
			Dictionary: dataset.Dictionary, RowCount: len(s.Rows), Snapshot: s,
		}, nil
	}
	return bi.Result{}, errors.New("样例中没有这组门店的完整结果")
}

func sameStores(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for _, id := range a {
		if !slices.Contains(b, id) {
			return false
		}
	}
	return true
}
