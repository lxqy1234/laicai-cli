package bi

import (
	"bytes"
	"encoding/json"
	"strings"
)

// Responses retain the server’s raw metrics, including nulls and unrounded decimal values.
type AppliedFilters struct {
	StoreIDs []string `json:"storeIds"`
	Month    string   `json:"month,omitempty"`
	Start    string   `json:"start,omitempty"`
	End      string   `json:"end,omitempty"`
	Period   string   `json:"period,omitempty"`
}

type Snapshot struct {
	Filters AppliedFilters    `json:"filters"`
	Summary json.RawMessage   `json:"summary"`
	Rows    []json.RawMessage `json:"rows"`
}

type Result struct {
	OK            bool              `json:"ok"`
	SchemaVersion string            `json:"schemaVersion"`
	Dataset       string            `json:"dataset"`
	Label         string            `json:"label"`
	Dictionary    map[string]string `json:"dictionary"`
	Truncated     bool              `json:"truncated"`
	RowCount      int               `json:"rowCount"`
	Snapshot
}

// A valid JSON response for a different period or store set is not a result
// for this request. Only BI supplies the default period and the aggregate.
func (v Result) MatchesOverview(r Request, scope Scope) bool {
	if !v.OK || v.Dataset != Realtime || v.SchemaVersion != "1.0" ||
		v.Rows == nil || v.RowCount != len(v.Rows) || !bytes.HasPrefix(v.Summary, []byte("{")) {
		return false
	}
	f := v.Filters
	if r.Params["month"] != "" && f.Month != r.Params["month"] ||
		r.Params["start"] != "" && (f.Start != r.Params["start"] || f.End != r.Params["end"]) ||
		r.Params["period"] != "" && f.Period != r.Params["period"] {
		return false
	}
	expected := scope.AllowedStoreIDs
	if ids := r.Params["storeIds"]; ids != "" {
		expected = strings.Split(ids, ",")
	}
	if len(expected) != len(f.StoreIDs) || v.RowCount > len(expected) {
		return false
	}
	remaining := make(map[string]bool, len(expected))
	for _, id := range expected {
		remaining[id] = true
	}
	for _, id := range f.StoreIDs {
		if !remaining[id] {
			return false
		}
		delete(remaining, id)
	}
	return true
}
