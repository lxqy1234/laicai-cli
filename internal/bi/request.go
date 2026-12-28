// Package bi describes the BI contract without credentials or server addresses.
package bi

import (
	"errors"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/lxqy1234/laicai-cli/internal/version"
)

const Realtime = "realtime"
const AccessHandshake = "v1"

// Request describes what the client would send, without a host or either credential.
type Request struct {
	Method  string            `json:"method"`
	Path    string            `json:"path"`
	Params  map[string]string `json:"params"`
	Headers map[string]string `json:"headers"`
}

func (r Request) URI() string {
	values := url.Values{}
	for name, value := range r.Params {
		values.Set(name, value)
	}
	return (&url.URL{Path: r.Path, RawQuery: values.Encode()}).RequestURI()
}

func read(path string) Request {
	return Request{
		Method: "GET", Path: "/openapi/ai-share/" + path,
		Params: map[string]string{},
		Headers: map[string]string{
			"X-BI-CLI-Client":          "laicai-cli",
			"X-BI-CLI-Version":         version.Protocol,
			"X-BI-CLI-Desktop-Version": version.CLI,
			"X-BI-CLI-Policy":          AccessHandshake,
		},
	}
}

// BI returns the complete authorized catalog. A dataset argument is a local selection.
func Schema() Request { return read("schema") }

type Filters struct {
	Month, Start, End, Period, StoreIDs string
}

// Match the UUID forms accepted by BI's z.uuid(), including nil and max UUIDs.
var uuid = regexp.MustCompile(`^(?:[0-9a-f]{8}-[0-9a-f]{4}-[1-8][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}|00000000-0000-0000-0000-000000000000|ffffffff-ffff-ffff-ffff-ffffffffffff)$`)

func storeList(raw string) (string, error) {
	parts := strings.Split(raw, ",")
	if len(parts) > 1000 {
		return "", errors.New("一次最多指定 1000 个门店 UUID")
	}
	var ids []string
	seen := make(map[string]bool)
	for _, part := range parts {
		id := strings.ToLower(strings.TrimSpace(part))
		if !uuid.MatchString(id) {
			return "", errors.New("--store-ids 需要有效的门店 UUID，多个值用英文逗号分隔")
		}
		if !seen[id] {
			ids = append(ids, id)
			seen[id] = true
		}
	}
	return strings.Join(ids, ","), nil
}

// Both query realtime and operations +overview use this exact normalization.
// In particular, omit an unspecified time window; only BI may choose its live default.
func Overview(f Filters) (Request, error) {
	r := read("query")
	r.Params["dataset"] = Realtime
	hasRange := f.Start != "" || f.End != ""
	if f.Month != "" && hasRange {
		return Request{}, errors.New("--month 与 --start、--end 不能同时使用")
	}
	if f.Month != "" {
		if _, err := time.Parse("2006-01", f.Month); err != nil {
			return Request{}, errors.New("--month 需要有效月份 YYYY-MM")
		}
		r.Params["month"] = f.Month
	}
	if hasRange {
		start, e1 := time.Parse(time.DateOnly, f.Start)
		end, e2 := time.Parse(time.DateOnly, f.End)
		if e1 != nil || e2 != nil {
			return Request{}, errors.New("--start 和 --end 需成对提供有效日期 YYYY-MM-DD")
		}
		if end.Before(start) || end.Sub(start) > 365*24*time.Hour {
			return Request{}, errors.New("结束日不能早于开始日，含首尾最多 366 天")
		}
		r.Params["start"], r.Params["end"] = f.Start, f.End
	}
	if f.Period != "" {
		if !slices.Contains([]string{"day", "week", "month", "range"}, f.Period) {
			return Request{}, errors.New("--period 仅支持 day、week、month 或 range")
		}
		r.Params["period"] = f.Period
	}
	if f.StoreIDs != "" {
		ids, err := storeList(f.StoreIDs)
		if err != nil {
			return Request{}, err
		}
		r.Params["storeIds"] = ids
	}
	return r, nil
}
