package command

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lxqy1234/laicai-cli/internal/bi"
	"github.com/lxqy1234/laicai-cli/internal/desktop"
	"github.com/lxqy1234/laicai-cli/internal/version"
)

func TestMain(m *testing.M) {
	desktop.MockKeyring()
	os.Exit(m.Run())
}

func TestUnconfiguredBuildDoesNotSuggestImpossibleLogin(t *testing.T) {
	var out, errs strings.Builder
	if Run([]string{"schema", "realtime"}, &out, &errs) != 3 ||
		!strings.Contains(errs.String(), "LOGIN_REQUIRED") || !strings.Contains(errs.String(), "未绑定授权公钥") {
		t.Fatal(errs.String())
	}
}

func runOK(t *testing.T, args ...string) string {
	t.Helper()
	var out, errs bytes.Buffer
	code := Run(args, &out, &errs)
	if code != 0 || errs.Len() != 0 || out.Len() == 0 {
		t.Fatalf("%q: exit %d, stdout=%q stderr=%q", args, code, out.String(), errs.String())
	}
	return out.String()
}

func decode[T any](t *testing.T, raw string) T {
	t.Helper()
	var value T
	if err := json.Unmarshal([]byte(raw), &value); err != nil {
		t.Fatal(err)
	}
	return value
}

func TestAgentInstallRequiresConfirmationWithoutMixingTextAndJSON(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("LOCALAPPDATA", filepath.Join(home, "AppData", "Local"))
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	var out, errs bytes.Buffer
	if code := Run([]string{"install", "--agent", "workbuddy"}, &out, &errs); code != 1 || out.Len() != 0 {
		t.Fatal(code, out.String(), errs.String())
	}
	var response struct {
		Error struct{ Code, Message string }
	}
	if json.Unmarshal(errs.Bytes(), &response) != nil || response.Error.Code != "CONFIRMATION_REQUIRED" ||
		!strings.Contains(response.Error.Message, "--yes") {
		t.Fatal(errs.String())
	}
	if _, err := os.Stat(filepath.Join(home, ".laicai")); !os.IsNotExist(err) {
		t.Fatal("changed an unconfirmed installation")
	}
}

func TestHelpIsOffline(t *testing.T) {
	for _, cmd := range []string{"", "doctor", "auth", "auth status", "auth login", "auth logout", "whoami", "operations", "operations +overview", "query", "query realtime", "schema", "schema realtime", "skills", "skills list", "install", "update", "skills install", "skills repair"} {
		t.Run(cmd, func(t *testing.T) {
			text := runOK(t, append(strings.Fields(cmd), "--help")...)
			if (cmd == "" || cmd == "install") && (!strings.Contains(text, "npx") ||
				!strings.Contains(text, "laicai-cli/blob/main/INSTALL.md") || strings.Contains(text, "laicai-cli install [")) {
				t.Fatal("first install must start from the npx guide")
			}
			if !strings.Contains(text, "laicai-cli") {
				t.Fatal(text)
			}
		})
	}
	if runOK(t) != runOK(t, "-h") {
		t.Fatal("empty invocation should show help")
	}
	if s := runOK(t, "--version"); s != "laicai-cli "+version.CLI+"\n" {
		t.Fatal(s)
	}
}

func TestHelpDescribesAvailableLogin(t *testing.T) {
	for _, cmd := range []string{"", "auth", "auth login", "auth status", "auth logout"} {
		text := runOK(t, append(strings.Fields(cmd), "--help")...)
		for _, want := range []string{"Apple 芯片 Mac", "Windows x64", "本机浏览器", "不支持设备码登录", "经营 BI 网页"} {
			if !strings.Contains(text, want) {
				t.Errorf("%q help missing %q", cmd, want)
			}
		}
		for _, obsolete := range []string{"仅支持 Apple 芯片 Mac", "无桌面时用另一台设备确认", "自动切换设备码", "输入本次设备码", "短会话"} {
			if strings.Contains(text, obsolete) {
				t.Errorf("%q help advertises unavailable login: %q", cmd, obsolete)
			}
		}
	}
	text := runOK(t, "auth", "login", "--device-code", "--help")
	for _, want := range []string{
		"--device-code 当前不可用", "不支持设备码登录", "配对号", "待激活",
		"--replace", "--local 不撤销服务端授权", "本人确认", "加密发送",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("auth login help missing %q", want)
		}
	}
}

func TestAliasesProduceIdenticalRequestsAndResults(t *testing.T) {
	for _, opts := range []string{
		"--demo",
		"--demo --month 2026-11 --period month",
		"--demo --store-ids 00000000-0000-4000-8000-000000000002",
		"--dry-run --start 2024-01-01 --end 2024-12-31 --period range",
		"--dry-run --month=2026-12 --store-ids 00000000-0000-4000-8000-000000000003",
	} {
		t.Run(opts, func(t *testing.T) {
			flags := strings.Fields(opts)
			normal := runOK(t, append([]string{"query", "realtime"}, flags...)...)
			short := runOK(t, append(flags, "operations", "+overview")...)
			if normal != short {
				t.Fatal("alias changed the normalized request or response")
			}
			if flags[0] == "--demo" {
				result := decode[queryOutput](t, normal)
				if !result.OK || result.Mode != "demo" || result.Notice == "" || result.Dataset != "realtime" || result.RowCount == 0 || result.Truncated || result.Request.Params["month"] != "2026-11" {
					t.Fatalf("bad demo response %s", normal)
				}
			} else {
				result := decode[preview](t, normal)
				if result.Mode != "dry-run" || result.Sent || result.ScopeChecked || result.Request.Params["dataset"] != "realtime" || strings.Contains(normal, "\"rows\"") {
					t.Fatal(normal)
				}
			}
		})
	}
}

func TestSchemaAndTableOutputs(t *testing.T) {
	raw := runOK(t, "schema", "realtime", "--demo")
	data := decode[schemaOutput](t, raw)
	if len(data.Datasets) != 1 || data.Datasets[0].Dictionary["da"] == "" || data.Scope.StoreCount != 2 || data.Mode != "demo" || data.Request.Path != "/openapi/ai-share/schema" || len(data.Request.Params) > 0 {
		t.Fatal(raw)
	}
	for cmd, wants := range map[string][]string{
		"schema --demo":                 {"虚构", "示例区域", "realtime", "storeIds", data.Scope.AllowedStoreIDs[0]},
		"schema --dry-run":              {"未发送", "GET /openapi/ai-share/schema"},
		"operations +overview --demo":   {"离线样例", "范围汇总", "252000", "—", "540"},
		"query realtime --dry-run":      {"GET /openapi/ai-share/query?dataset=realtime", "1.4.0", "X-BI-CLI-Desktop-Version: " + version.CLI, "X-BI-CLI-Policy: v1"},
		"skills list --agent workbuddy": {"laicai-shared", "workbuddy", "未执行安装"},
		"doctor":                        {"PATH", "协议", "离线"},
		"auth status":                   {"未连接", "未配置"},
	} {
		t.Run(cmd, func(t *testing.T) {
			table := runOK(t, append(strings.Fields(cmd), "--format", "table")...)
			for _, s := range wants {
				if !strings.Contains(table, s) {
					t.Errorf("missing %q in %s", s, table)
				}
			}
		})
	}
}

func TestOverviewExplainsStoreAveragesWithoutReplacingBISummary(t *testing.T) {
	q := decode[queryOutput](t, runOK(t, "operations", "+overview", "--demo"))
	if !strings.Contains(q.SummaryBasis["attain"], "不参与平均") ||
		!strings.Contains(q.SummaryBasis["efficiency"], "门店等权") ||
		!strings.Contains(q.SummaryBasis["tb"], "不是开台总数") {
		t.Fatal(q.SummaryBasis)
	}
	var summary struct{ Da, Attain, Efficiency, Tb, At float64 }
	if err := json.Unmarshal(q.Summary, &summary); err != nil || summary.Da != 252000 ||
		summary.Attain != 90 || summary.Efficiency != 540 || summary.Tb != 675 || summary.At != 155 {
		t.Fatal("wrong overview aggregate", err, summary)
	}
	// A live custom value must remain exactly as supplied by BI.
	original := json.RawMessage(`{"efficiency":418.0000321,"attain":null}`)
	q.Result.Summary = original
	live := overviewOutput(provenance{Mode: "live"}, q.Result)
	if !bytes.Equal(live.Summary, original) || live.SummaryBasis["efficiency"] != q.SummaryBasis["efficiency"] {
		t.Fatal("presentation changed BI data or applied a different demo rule")
	}
}

func TestOverviewReportingCoverage(t *testing.T) {
	var result bi.Result
	result.Filters.StoreIDs = []string{"store-a", "store-b"}
	result.Filters.Month = "2026-11"
	result.Summary = json.RawMessage(`{"storeCount":0,"dr":0,"da":0}`)
	for _, tt := range []struct {
		name        string
		rows        int
		truncated   bool
		want, avoid string
	}{
		{"missing all", 0, false, "没有日报记录，不代表营收为零", "范围汇总"},
		{"partially reported", 1, false, "1 家门店没有日报，未纳入汇总", "结果已截断"},
		{"truncated", 1, true, "结果已截断", "没有日报"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			snapshot := result
			snapshot.Truncated = tt.truncated
			snapshot.RowCount = tt.rows
			if tt.rows != 0 {
				snapshot.Rows = []json.RawMessage{json.RawMessage(`{"store":"测试长名称门店","days":7,"dr":12.34,"da":0,"attain":null}`)}
				snapshot.Summary = json.RawMessage(`{"storeCount":1,"dr":12.34,"da":0,"attain":null}`)
			}
			q := overviewOutput(provenance{Mode: "live", Notice: "经营 BI"}, snapshot)
			for _, format := range []string{"table", "json"} {
				var b bytes.Buffer
				if display(&b, format, q) != 0 || !strings.Contains(b.String(), tt.want) || strings.Contains(b.String(), tt.avoid) {
					t.Fatalf("%s: %s", format, b.String())
				}
				if format == "table" && tt.truncated && strings.Contains(b.String(), "范围汇总") {
					t.Fatal("a truncated table cannot claim complete totals")
				}
				if format == "table" && tt.rows == 1 {
					for _, field := range []string{"查询 2 家门店，返回 1 家", "日报天数", "7  测试长名称门店", "0.00", "—"} {
						if !strings.Contains(b.String(), field) {
							t.Fatalf("missing %q from %s", field, b.String())
						}
					}
				}
			}
		})
	}
}

func TestNoImplicitSamplesOrUntrustedOutput(t *testing.T) {
	const secret = "do-not-echo-this-canary"
	for _, tc := range []struct {
		args string
		exit int
		code string
	}{
		{"schema", 3, "LOGIN_REQUIRED"},
		{"operations +overview", 3, "LOGIN_REQUIRED"},
		{"query realtime", 3, "LOGIN_REQUIRED"},
		{"whoami", 3, "LOGIN_REQUIRED"},
		{"doctor --online", 3, "LOGIN_REQUIRED"},
		{"auth login", 3, "SIGNER_NOT_CONFIGURED"},
		{"auth login --local", 2, "INVALID_ARGUMENT"},
		{"auth logout --replace", 2, "INVALID_ARGUMENT"},
		{"auth login --device-code", 3, "SIGNER_NOT_CONFIGURED"},
		{"auth login --device-code --replace", 3, "SIGNER_NOT_CONFIGURED"},
		{"auth login --device-code=invalid", 2, "INVALID_ARGUMENT"},
		{"auth logout --device-code", 2, "INVALID_ARGUMENT"},
		{"install --recover", 2, "INVALID_ARGUMENT"},
		{"install --recover --yes --agent codex", 2, "INVALID_ARGUMENT"},
		{"install --recover --yes --migrate", 2, "INVALID_ARGUMENT"},
		{"update --recover --yes", 2, "INVALID_ARGUMENT"},
		{"schema --online", 2, "INVALID_ARGUMENT"},
		{"query realtime --demo --month 2027-01", 5, "DEMO_WINDOW_UNAVAILABLE"},
		{"query realtime --demo --store-ids 00000000-0000-4000-8000-000000000001,00000000-0000-4000-8000-000000000009", 4, "SCOPE_FORBIDDEN"},
		{"schema --demo --dry-run", 2, "INVALID_ARGUMENT"},
		{"schema --demo --period month", 2, "INVALID_ARGUMENT"},
		{"doctor --agent workbuddy", 2, "INVALID_ARGUMENT"},
		{"--format table", 2, "INVALID_ARGUMENT"},
		{"skills install", 2, "INVALID_ARGUMENT"},
		{"update --check --yes", 2, "INVALID_ARGUMENT"},
		{"update --dry-run", 2, "INVALID_ARGUMENT"},
		{"install --agent workbuddy,workbuddy", 2, "INVALID_ARGUMENT"},
		{"skills install --agent codex --dry-run --yes", 2, "INVALID_ARGUMENT"},
		{"skills repair --migrate", 2, "INVALID_ARGUMENT"},
		{"install --demo", 2, "INVALID_ARGUMENT"},
		{"schema --yes", 2, "INVALID_ARGUMENT"},
		{"publish", 2, "UNKNOWN_COMMAND"},
		{"skills list --agent invalid", 2, "INVALID_ARGUMENT"},
		{"query realtime --month= --demo", 2, "INVALID_ARGUMENT"},
		{"query realtime --start --dry-run", 2, "INVALID_ARGUMENT"},
		{"query realtime --demo --month 2026-11 --month 2026-12", 2, "INVALID_ARGUMENT"},
		{"query realtime --dry-run --granularity day", 2, "INVALID_ARGUMENT"},
		{"--version --demo", 2, "INVALID_ARGUMENT"},
		{"--format csv doctor", 2, "INVALID_ARGUMENT"},
		{"query realtime --demo=true", 2, "INVALID_ARGUMENT"},
		{"auth status " + secret, 2, "INVALID_ARGUMENT"},
		{"query " + secret, 2, "UNKNOWN_COMMAND"},
		{"query realtime --dry-run --month " + secret, 2, "INVALID_ARGUMENT"},
		{"query realtime --token " + secret, 2, "INVALID_ARGUMENT"},
		{"--" + secret, 2, "INVALID_ARGUMENT"},
	} {
		t.Run(tc.args, func(t *testing.T) {
			var out, errs bytes.Buffer
			got := Run(strings.Fields(tc.args), &out, &errs)
			if got != tc.exit || out.Len() != 0 || strings.Contains(errs.String(), secret) {
				t.Fatalf("exit=%d stdout=%q stderr=%q", got, out.String(), errs.String())
			}
			var response struct {
				OK    bool
				Error struct{ Code, Message string }
			}
			if err := json.Unmarshal(errs.Bytes(), &response); err != nil || response.OK || response.Error.Code != tc.code || response.Error.Message == "" {
				t.Fatal(errs.String())
			}
		})
	}
}

func TestLocalStateIsReadOnlyAndIndependentOfV1(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, "独立 Codex"))
	for _, dir := range []string{".workbuddy/skills/laicai-bi", "独立 Codex/skills/laicai-dishes", ".laicai-bi"} {
		if err := os.MkdirAll(filepath.Join(home, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(home, ".laicai-bi", "credentials")
	const marker = "v1-unreadable-credential-canary"
	if err := os.WriteFile(path, []byte(marker), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LAICAI_BI_GATEWAY_KEY", marker)
	t.Setenv("LAICAI_BI_SHARE_TOKEN", marker)
	t.Setenv("LAICAI_BI_CREDENTIALS_FILE", path)
	diag := runOK(t, "doctor")
	status := runOK(t, "auth", "status")
	list := runOK(t, "skills", "list", "--agent", "codex")
	for _, raw := range []string{diag, status, list, runOK(t, "query", "realtime", "--dry-run"), runOK(t, "schema", "--demo")} {
		if strings.Contains(raw, marker) || strings.Contains(raw, home) {
			t.Fatal("private data in CLI output")
		}
	}
	d := decode[diagnostics](t, diag)
	if d.Mode != "offline" || d.SkillCount != 6 || d.ProtocolVersion != "1.4.0" || len(d.Targets) != 2 || len(d.Targets[0].Legacy) != 1 {
		t.Fatal(diag)
	}
	a := decode[desktop.Status](t, status)
	if a.Account != nil || a.ExpiresAt != nil || a.LastVerifiedAt != nil || a.Status != "not_connected" || a.Gateway != "not_configured" {
		t.Fatal(status)
	}
	inv := decode[inventory](t, list)
	if len(inv.Targets) != 1 || inv.Targets[0].Agent != "codex" || len(inv.Targets[0].Existing) != 1 || len(inv.Skills) != 6 {
		t.Fatal(list)
	}
	content, err := os.ReadFile(path)
	if err != nil || string(content) != marker {
		t.Fatal("v1 state modified")
	}
	items, err := os.ReadDir(filepath.Join(home, ".workbuddy", "skills"))
	if err != nil || len(items) != 1 || items[0].Name() != "laicai-bi" {
		t.Fatal("modified host directory")
	}
}

func TestFailurePreservesStringErrorAndReportsSeparateRecovery(t *testing.T) {
	var out bytes.Buffer
	p := &desktop.Problem{Exit: 6, Code: "RATE_LIMITED", Message: "请等待",
		Recovery: &desktop.Recovery{HTTPStatus: 429, Action: "wait", RetryAfterSeconds: 17, Local: true}}
	if got := report(&out, p); got != 6 {
		t.Fatalf("exit %d", got)
	}
	var response struct {
		OK       bool
		Error    map[string]string
		Recovery desktop.Recovery
	}
	if err := json.Unmarshal(out.Bytes(), &response); err != nil || response.OK || response.Error["code"] != p.Code ||
		response.Error["message"] != p.Message || response.Recovery != *p.Recovery {
		t.Fatalf("bad response: %s", out.String())
	}
	out.Reset()
	fail(&out, 2, "INVALID_ARGUMENT", "检查参数")
	if strings.Contains(out.String(), "recovery") {
		t.Fatal("unrelated error shape changed")
	}
}
