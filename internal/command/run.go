// Package command separates offline examples and previews from direct BI calls.
package command

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"runtime"

	"github.com/lxqy1234/laicai-cli/internal/bi"
	"github.com/lxqy1234/laicai-cli/internal/demo"
	"github.com/lxqy1234/laicai-cli/internal/desktop"
	"github.com/lxqy1234/laicai-cli/internal/host"
	"github.com/lxqy1234/laicai-cli/internal/install"
	"github.com/lxqy1234/laicai-cli/internal/release"
	"github.com/lxqy1234/laicai-cli/internal/version"
	"github.com/lxqy1234/laicai-cli/skills"
)

type diagnostics struct {
	OK                bool          `json:"ok"`
	Mode              string        `json:"mode"`
	OS                string        `json:"os"`
	Arch              string        `json:"arch"`
	CLIVersion        string        `json:"cliVersion"`
	ProtocolVersion   string        `json:"protocolVersion"`
	SkillsVersion     string        `json:"skillsVersion"`
	SkillCount        int           `json:"skillCount"`
	SignerConfigured  bool          `json:"signerConfigured"`
	ReleaseConfigured bool          `json:"releaseConfigured"`
	Environment       string        `json:"environment"`
	PathStatus        string        `json:"pathStatus"`
	Targets           []host.Target `json:"targets"`
}

type inventory struct {
	OK      bool          `json:"ok"`
	Mode    string        `json:"mode"`
	Version string        `json:"skillsVersion"`
	Skills  []skills.Info `json:"skills"`
	Targets []host.Target `json:"targets"`
}

type preview struct {
	OK           bool       `json:"ok"`
	Mode         string     `json:"mode"`
	Sent         bool       `json:"sent"`
	ScopeChecked bool       `json:"scopeChecked"`
	Request      bi.Request `json:"request"`
}

type provenance struct {
	Mode    string     `json:"mode"`
	Notice  string     `json:"notice"`
	Request bi.Request `json:"request"`
}

type schemaOutput struct {
	provenance
	bi.Catalog
}

type queryOutput struct {
	provenance
	SummaryBasis map[string]string `json:"summaryBasis"`
	bi.Result
}

const offlineNotice = "离线样例，仅含虚构门店，不代表本人权限或真实经营数据。"

func Run(args []string, out, errOut io.Writer) int {
	return RunContext(context.Background(), args, out, errOut)
}

func RunContext(ctx context.Context, args []string, out, errOut io.Writer) int {
	o, err := parse(args)
	if err != nil {
		return fail(errOut, 2, "INVALID_ARGUMENT", err.Error())
	}
	if o.command == "--version" {
		fmt.Fprintln(out, "laicai-cli", version.CLI)
		return 0
	}
	usageText := help(o.command)
	if usageText == "" {
		return fail(errOut, 2, "UNKNOWN_COMMAND", "当前版本不支持该命令或数据集，请查看 laicai-cli --help")
	}
	if o.help || o.command == "operations" || o.command == "query" || o.command == "auth" || o.command == "skills" {
		fmt.Fprintln(out, usageText)
		return 0
	}
	if o.setup() {
		return setup(ctx, release.GitHub{}, o, out, errOut)
	}
	client := desktop.New()
	if o.online || o.command == "whoami" {
		identity, err := client.WhoAmI(ctx, o.online)
		if err != nil {
			return report(errOut, err)
		}
		return display(out, o.format, identity)
	}
	switch o.command {
	case "doctor", "skills list":
		list, err := skills.List()
		if err != nil {
			return fail(errOut, 1, "SKILL_INVALID", "内置 Skill 清单不完整")
		}
		var names []string
		for _, s := range list {
			names = append(names, s.Name)
		}
		targets := host.Inspect(o.agent, names)
		if o.command == "doctor" {
			d := diagnostics{OK: true, Mode: "offline", OS: runtime.GOOS, Arch: runtime.GOARCH,
				CLIVersion: version.CLI, ProtocolVersion: version.Protocol, SkillsVersion: version.Skills,
				SkillCount: len(list), PathStatus: host.PathStatus(install.ActiveEntry()), Targets: targets,
				ReleaseConfigured: release.PublicKey() != nil,
				SignerConfigured:  client.Configured(), Environment: desktop.Environment()}
			return display(out, o.format, d)
		}
		return display(out, o.format, inventory{OK: true, Mode: "offline", Version: version.Skills, Skills: list, Targets: targets})
	case "auth status", "auth login", "auth logout":
		var s desktop.Status
		switch o.command {
		case "auth status":
			s, err = client.Status()
		case "auth login":
			if o.deviceCode {
				s, err = client.LoginDevice(ctx, o.replace, errOut)
			} else {
				s, err = client.Login(ctx, o.replace, errOut)
			}
		case "auth logout":
			s, err = client.Logout(ctx, o.local)
		}
		if err != nil {
			return report(errOut, err)
		}
		return display(out, o.format, s)
	}
	return dataCommand(ctx, client, o, out, errOut)
}

func report(w io.Writer, err error) int {
	var problem *desktop.Problem
	if errors.As(err, &problem) {
		return failure(w, problem.Exit, problem.Code, problem.Message, problem.Recovery)
	}
	switch err {
	case bi.ErrScope:
		return fail(w, 4, "SCOPE_FORBIDDEN", err.Error())
	case bi.ErrDataset:
		return fail(w, 4, "DATASET_FORBIDDEN", err.Error())
	case bi.ErrParam:
		return fail(w, 4, "PARAM_FORBIDDEN", err.Error())
	}
	return fail(w, 1, "CLI_ERROR", "命令执行失败，请运行 laicai-cli doctor。")
}

func dataCommand(ctx context.Context, client *desktop.Client, o options, out, errOut io.Writer) int {
	r := bi.Schema()
	if o.query() {
		// The sample has a fixed month. Make its request reproducible even when
		// today's BI default month differs. A dry-run never adds that default.
		if o.demo && o.filters.Month == "" && o.filters.Start == "" && o.filters.End == "" {
			o.filters.Month = demo.Month
		}
		var err error
		r, err = bi.Overview(o.filters)
		if err != nil {
			return fail(errOut, 2, "INVALID_ARGUMENT", err.Error())
		}
	}
	if o.dryRun {
		return display(out, o.format, preview{OK: true, Mode: "dry-run", Request: r})
	}
	info := provenance{Mode: "live", Notice: "经营 BI · 当前账号授权范围（" + desktop.Environment() + "）", Request: r}
	var sample demo.Data
	var err error
	if o.demo {
		info.Mode, info.Notice = "demo", offlineNotice
		sample, err = demo.Load()
		if err != nil {
			return fail(errOut, 1, "INVALID_SAMPLE", "无法读取内置样例")
		}
	}
	if o.schema() {
		catalog := sample.Schema
		if !o.demo {
			catalog, err = client.Schema(ctx)
			if err != nil {
				return report(errOut, err)
			}
		}
		if o.command == "schema realtime" {
			ds, err := catalog.Lookup(bi.Realtime)
			if err != nil {
				return report(errOut, err)
			}
			catalog.Datasets = []bi.Dataset{ds}
		}
		return display(out, o.format, schemaOutput{info, catalog})
	}
	var result bi.Result
	if o.demo {
		result, err = sample.Query(r)
		switch {
		case errors.Is(err, bi.ErrScope):
			return fail(errOut, 4, "SCOPE_FORBIDDEN", "离线样例："+err.Error()+"。请用 schema --demo 查看示例门店。")
		case errors.Is(err, demo.ErrWindow):
			return fail(errOut, 5, "DEMO_WINDOW_UNAVAILABLE", err.Error())
		case err != nil && err != bi.ErrDataset && err != bi.ErrParam:
			return fail(errOut, 1, "INVALID_SAMPLE", err.Error())
		}
	} else {
		result, err = client.Overview(ctx, r)
	}
	if err != nil {
		return report(errOut, err)
	}
	return display(out, o.format, overviewOutput(info, result))
}

// Filters cover the requested stores. Realtime rows only cover stores with
// daily records, so distinguish missing reports from reported zero revenue.
func overviewOutput(info provenance, result bi.Result) queryOutput {
	switch {
	case result.Truncated:
		info.Notice += "。结果已截断，请收窄时间或门店范围。"
	case result.RowCount == 0:
		info.Notice += "。所选范围内没有日报记录，不代表营收为零。"
	case result.RowCount < len(result.Filters.StoreIDs):
		info.Notice += fmt.Sprintf("。%d 家门店没有日报，未纳入汇总，不代表营收为零。", len(result.Filters.StoreIDs)-result.RowCount)
	}
	// Single-store formulas from the dictionary do not describe the scope
	// aggregate. Explain it next to the answer, without recalculating BI values.
	return queryOutput{provenance: info, Result: result, SummaryBasis: map[string]string{
		"da":         "期间实收按门店求和（元）。",
		"attain":     "各店有效达成率的算术平均（%），不是合计实收除以合计目标。目标无效的门店为 null，不参与平均，不能判为未达标。",
		"efficiency": "各店有效人效的算术平均（元/人日），门店等权，不是总实收除以总人日。",
		"at":         "各店有效桌均的算术平均（元）。按每日开台数加权只用于计算单店桌均。",
		"tb":         "各店开台数的平均值，不是开台总数。",
	}}
}

func fail(w io.Writer, exit int, code, message string) int {
	return failure(w, exit, code, message, nil)
}

func failure(w io.Writer, exit int, code, message string, recovery *desktop.Recovery) int {
	// Keep error.code and error.message string-only for existing consumers.
	reply := map[string]any{"ok": false, "error": map[string]string{"code": code, "message": message}}
	if recovery != nil {
		reply["recovery"] = recovery
	}
	_ = json.NewEncoder(w).Encode(reply)
	return exit
}
