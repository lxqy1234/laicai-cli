package bi

import (
	"errors"
	"slices"
	"strings"
)

type Dataset struct {
	Dataset       string            `json:"dataset"`
	Title         string            `json:"title"`
	Dictionary    map[string]string `json:"dictionary"`
	AllowedParams []string          `json:"allowedParams"`
}

type Scope struct {
	AuditStoreIDs   []string `json:"auditStoreIds,omitempty"`
	AllowedStoreIDs []string `json:"allowedStoreIds"`
	StoreCount      int      `json:"storeCount"`
	IsHeadquarters  bool     `json:"isHeadquarters"`
	Summary         string   `json:"scopeSummary"`
}

type Catalog struct {
	OK            bool      `json:"ok"`
	SchemaVersion string    `json:"schemaVersion"`
	Label         string    `json:"label"`
	RoleCode      string    `json:"roleCode"`
	RoleName      string    `json:"roleName"`
	Datasets      []Dataset `json:"datasets"`
	Scope         Scope     `json:"scope"`
}

var (
	ErrDataset = errors.New("当前目录没有授权该数据集")
	ErrParam   = errors.New("当前目录不允许使用所选筛选条件")
	ErrScope   = errors.New("指定的门店不全在授权范围内，已取消整次查询")
)

func (c Catalog) Lookup(name string) (Dataset, error) {
	for _, d := range c.Datasets {
		if d.Dataset == name {
			return d, nil
		}
	}
	return Dataset{}, ErrDataset
}

// CheckOverview is a local preflight, never a replacement for server-side checks.
// Explicit selections must be authorized in full. An empty scope is not "all stores".
func (c Catalog) CheckOverview(r Request) (Dataset, error) {
	if !c.OK || r.Method != "GET" || r.Path != "/openapi/ai-share/query" || r.Params["dataset"] != Realtime {
		return Dataset{}, ErrDataset
	}
	data, err := c.Lookup(Realtime)
	if err != nil {
		return Dataset{}, err
	}
	for k := range r.Params {
		if k != "dataset" && !slices.Contains(data.AllowedParams, k) {
			return Dataset{}, ErrParam
		}
	}
	if len(c.Scope.AllowedStoreIDs) == 0 {
		return Dataset{}, ErrScope
	}
	if ids, ok := r.Params["storeIds"]; ok {
		for _, id := range strings.Split(ids, ",") {
			if !slices.Contains(c.Scope.AllowedStoreIDs, id) {
				return Dataset{}, ErrScope
			}
		}
	}
	return data, nil
}
