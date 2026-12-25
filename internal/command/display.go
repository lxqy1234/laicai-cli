package command

import (
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/lxqy1234/laicai-cli/internal/bi"
	"github.com/lxqy1234/laicai-cli/internal/desktop"
	"github.com/lxqy1234/laicai-cli/internal/host"
	"github.com/lxqy1234/laicai-cli/internal/install"
	"github.com/lxqy1234/laicai-cli/skills"
)

func display(out io.Writer, format string, v any) int {
	if format != "table" {
		enc := json.NewEncoder(out)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(v); err != nil {
			return 1
		}
		return 0
	}
	var b strings.Builder
	switch data := v.(type) {
	case install.Plan:
		showPlan(&b, data)
	case diagnostics:
		fmt.Fprintf(&b, "来菜 CLI %s  ·  %s/%s  ·  离线检查（%s）\n", data.CLIVersion, data.OS, data.Arch, data.Environment)
		if data.SignerConfigured {
			fmt.Fprintln(&b, "授权签发公钥  已绑定")
		} else {
			fmt.Fprintln(&b, "授权签发公钥  未绑定，此构建不能登录")
		}
		if data.ReleaseConfigured {
			fmt.Fprintln(&b, "版本验签公钥  已绑定")
		} else {
			fmt.Fprintln(&b, "版本验签公钥  未绑定，此构建不能在线更新")
		}
		fmt.Fprintf(&b, "BI 协议  %s    Skill  %s（内置 %d 个，开放 2 个）\n", data.ProtocolVersion, data.SkillsVersion, data.SkillCount)
		status := map[string]string{"current": "指向当前程序", "different_binary": "指向其他版本", "not_on_path": "未找到命令，可直接使用程序路径", "unknown": "无法确认"}
		fmt.Fprintln(&b, "PATH    ", status[data.PathStatus])
		showTargets(&b, data.Targets)
	case desktop.Status:
		fmt.Fprintln(&b, data.Notice)
		if data.Account == nil {
			fmt.Fprintln(&b, "本版账号  未连接    网关  未配置    上次登录核验  无")
		} else {
			gateway := map[string]string{"saved": "已保存", "verified": "已核验"}
			fmt.Fprintf(&b, "账号  %s    网关  %s\n", *data.Account, gateway[data.Gateway])
			last := "无"
			if data.LastVerifiedAt != nil {
				last = *data.LastVerifiedAt
			}
			fmt.Fprintf(&b, "到期  %s    上次登录核验  %s\n", *data.ExpiresAt, last)
		}
	case desktop.Identity:
		fmt.Fprintf(&b, "账号  %s  ·  %s\n%s  ·  %d 个授权数据集\n到期  %s\n", data.Account, data.Role, data.Scope, data.DatasetCount, *data.ExpiresAt)
	case inventory:
		fmt.Fprintf(&b, "内置 Skill %s（%d 个，未执行安装）\n", data.Version, len(data.Skills))
		for _, s := range data.Skills {
			stage := "仅口径"
			if skills.Pilot(s.Name) {
				stage = "已开放"
			}
			fmt.Fprintf(&b, "  %-19s  %s · %s\n", s.Name, stage, s.Description)
		}
		showTargets(&b, data.Targets)
	case preview:
		fmt.Fprintln(&b, "请求预览 · 未发送，未校验账号和门店权限")
		fmt.Fprintln(&b, data.Request.Method, data.Request.URI())
		fmt.Fprintln(&b, "X-BI-CLI-Client:", data.Request.Headers["X-BI-CLI-Client"])
		fmt.Fprintln(&b, "X-BI-CLI-Version:", data.Request.Headers["X-BI-CLI-Version"])
		fmt.Fprintln(&b, "X-BI-CLI-Desktop-Version:", data.Request.Headers["X-BI-CLI-Desktop-Version"])
	case schemaOutput:
		fmt.Fprintln(&b, data.Notice)
		fmt.Fprintf(&b, "%s · %s\n", data.RoleName, data.Scope.Summary)
		for _, ds := range data.Datasets {
			fmt.Fprintf(&b, "%s  %s    可用参数：%s\n", ds.Dataset, ds.Title, strings.Join(ds.AllowedParams, ", "))
		}
		for _, id := range data.Scope.AllowedStoreIDs {
			fmt.Fprintln(&b, "  ", id)
		}
		fmt.Fprintln(&b, "查看字段字典请使用 --format json。")
	case queryOutput:
		fmt.Fprintln(&b, data.Notice)
		if err := showOverview(&b, data.Result); err != nil {
			return 1
		}
	}
	if _, err := io.WriteString(out, b.String()); err != nil {
		return 1
	}
	return 0
}

func showTargets(w io.Writer, targets []host.Target) {
	state := map[string]string{"absent": "目录不存在", "directory": "目录存在", "unavailable": "无法检查", "not_directory": "被文件占用"}
	for _, t := range targets {
		fmt.Fprintf(w, "%-10s %s  %s\n", t.Agent, t.Root, state[t.State])
		if len(t.Legacy) > 0 {
			fmt.Fprintln(w, "  旧版同名项：", strings.Join(t.Legacy, "、"))
		}
		if len(t.Existing) > 0 {
			fmt.Fprintln(w, "  新版同名项：", strings.Join(t.Existing, "、"))
		}
	}
	fmt.Fprintln(w, "目录检查只读，不能证明客户端已加载 Skill。")
}

// JSON remains the full-fidelity output. The table projects only common fields,
// keeping BI's own summary and distinguishing null from zero.
func showOverview(w io.Writer, r bi.Result) error {
	window := r.Filters.Month
	if window == "" {
		window = r.Filters.Start + " 至 " + r.Filters.End
	}
	if window == " 至 " {
		window = "BI 默认时间范围"
	}
	fmt.Fprintf(w, "经营概览  %s  ·  查询 %d 家门店，返回 %d 家\n", window, len(r.Filters.StoreIDs), r.RowCount)
	if r.RowCount == 0 {
		return nil
	}
	// Print variable-width Chinese store names last so they cannot shift the figures.
	fmt.Fprintln(w, " 期间应收(元)   期间实收(元)   达成率(%)   人效(元/人日)  日报天数  门店")
	printRow := func(raw json.RawMessage, label string) error {
		var row struct {
			Store                      string
			Days                       *int
			Dr, Da, Attain, Efficiency json.Number
		}
		if err := json.Unmarshal(raw, &row); err != nil {
			return err
		}
		days := "—"
		if label == "" {
			label = row.Store
			if row.Days != nil {
				days = strconv.Itoa(*row.Days)
			}
		}
		fmt.Fprintf(w, "%13s  %13s   %9s   %13s  %8s  %s\n", num(row.Dr), num(row.Da), num(row.Attain), num(row.Efficiency), days, label)
		return nil
	}
	for _, row := range r.Rows {
		if err := printRow(row, ""); err != nil {
			return err
		}
	}
	if r.Truncated {
		return nil
	}
	if err := printRow(r.Summary, "范围汇总"); err != nil {
		return err
	}
	fmt.Fprintln(w, "— 表示无有效值，不按零处理。范围实收求和；达成率和人效分别取有效门店的算术平均，不用合计数相除。")
	return nil
}

func num(n json.Number) string {
	if n == "" {
		return "—"
	}
	v, err := n.Float64()
	if err != nil {
		return n.String()
	}
	return strconv.FormatFloat(v, 'f', 2, 64)
}
