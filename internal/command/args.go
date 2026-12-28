package command

import (
	"errors"
	"strings"

	"github.com/lxqy1234/laicai-cli/internal/bi"
)

type options struct {
	command                string
	online, replace, local bool
	help, demo, dryRun     bool
	check, yes, migrate    bool
	deviceCode, recover    bool
	format, agent          string
	filters                bi.Filters
}

func (o options) query() bool {
	return o.command == "query realtime" || o.command == "operations +overview"
}

func (o options) schema() bool {
	return o.command == "schema" || o.command == "schema realtime"
}

func (o options) setup() bool {
	switch o.command {
	case "install", "update", "skills install", "skills repair":
		return true
	}
	return false
}

func (o options) agents() []string {
	if o.agent == "" {
		return []string{}
	}
	return strings.Split(o.agent, ",")
}

// Allow global options before or after the command. Never repeat untrusted argument
// text in an error: a user may have pasted a legacy initialization command.
func parse(args []string) (options, error) {
	var o options
	var words []string
	values := map[string]*string{
		"--format": &o.format, "--agent": &o.agent,
		"--month": &o.filters.Month, "--start": &o.filters.Start, "--end": &o.filters.End,
		"--period": &o.filters.Period, "--store-ids": &o.filters.StoreIDs,
	}
	seen := make(map[string]bool)
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if !strings.HasPrefix(arg, "-") {
			if arg == "" || strings.ContainsAny(arg, " \t\r\n") || len(words) >= 2 {
				return o, errors.New("命令格式不正确，请查看 laicai-cli --help")
			}
			words = append(words, arg)
			continue
		}
		key, value, hasValue := strings.Cut(arg, "=")
		if key == "-h" {
			key = "--help"
		}
		if seen[key] {
			return o, errors.New("每个选项只能指定一次；多个门店请合并到 --store-ids")
		}
		seen[key] = true
		switch key {
		case "--help", "--version", "--demo", "--dry-run", "--online", "--replace", "--local", "--check", "--yes", "--migrate", "--device-code", "--recover":
			if hasValue {
				return o, errors.New("开关选项不接受值")
			}
		default:
			dest, known := values[key]
			if !known {
				return o, errors.New("不支持该选项，请查看 --help；不要传入密钥或自定义网址")
			}
			if !hasValue && i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
				i++
				value = args[i]
			}
			if strings.TrimSpace(value) == "" {
				return o, errors.New(key + " 需要一个非空参数")
			}
			*dest = value
		}
	}
	o.command = strings.Join(words, " ")
	if seen["--version"] {
		if len(args) != 1 {
			return o, errors.New("--version 需要单独使用")
		}
		o.command = "--version"
		return o, nil
	}
	o.help = seen["--help"] || len(args) == 0
	o.online, o.replace, o.local = seen["--online"], seen["--replace"], seen["--local"]
	if o.online && o.command != "doctor" || o.replace && o.command != "auth login" || o.local && o.command != "auth logout" {
		return o, errors.New("--online 仅用于 doctor，--replace 仅用于 auth login，--local 仅用于 auth logout")
	}
	o.deviceCode, o.recover = seen["--device-code"], seen["--recover"]
	if o.deviceCode && o.command != "auth login" {
		return o, errors.New("--device-code 仅用于 auth login，不接受配对码或网址")
	}
	if o.recover && (o.command != "install" || !seen["--yes"] || o.agent != "" || seen["--migrate"]) {
		return o, errors.New("仅在上次安装中断时，经确认使用 install --recover --yes，不指定新的安装选项")
	}
	o.demo, o.dryRun = seen["--demo"], seen["--dry-run"]
	o.check, o.yes, o.migrate = seen["--check"], seen["--yes"], seen["--migrate"]
	if o.check && o.command != "update" || o.yes && (!o.setup() || o.check || o.dryRun) ||
		o.migrate && o.command != "install" && o.command != "skills install" {
		return o, errors.New("请按命令帮助使用 --check、--yes 和 --migrate；仅安装时可确认迁移")
	}
	if o.command == "" && !o.help {
		return o, errors.New("请指定命令，或使用 laicai-cli --help 查看用法")
	}
	if o.format != "" && o.format != "json" && o.format != "table" {
		return o, errors.New("--format 仅支持 json 或 table")
	}
	if o.demo && o.dryRun {
		return o, errors.New("--demo 和 --dry-run 只能选择一种")
	}
	if (o.demo || o.dryRun && (!o.setup() || o.command == "update")) && !o.query() && !o.schema() {
		return o, errors.New("--demo 只用于目录与经营查询；更新检查请使用 update --check")
	}
	if o.filters != (bi.Filters{}) && !o.query() {
		return o, errors.New("日期、周期、门店参数仅用于经营概览查询")
	}
	if o.agent != "" && o.command != "install" && o.command != "skills install" && o.command != "skills list" {
		return o, errors.New("仅安装和 skills list 支持 --agent")
	}
	if o.command == "skills install" && o.agent == "" && !o.help {
		return o, errors.New("请用 --agent 指定 workbuddy 或 codex")
	}
	agents := o.agents()
	if o.command == "skills list" && len(agents) > 1 {
		return o, errors.New("skills list 每次只能指定一个宿主")
	}
	for i, a := range agents {
		if a != "workbuddy" && a != "codex" || i > 1 || i == 1 && a == agents[0] {
			return o, errors.New("每个宿主只能选择一次：workbuddy、codex 或 workbuddy,codex")
		}
	}
	return o, nil
}
