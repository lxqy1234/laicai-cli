package command

import (
	"github.com/lxqy1234/laicai-cli/internal/demo"
	"github.com/lxqy1234/laicai-cli/internal/version"
)

var usage = `来菜 CLI  ` + version.CLI + `  ·  经营概览
用法  laicai-cli <命令> [选项]

首次使用
  用 npx 安装：https://github.com/lxqy1234/laicai-cli/blob/main/INSTALL.md
  laicai-cli doctor
  laicai-cli auth login
  laicai-cli schema realtime --format table
  laicai-cli operations +overview --format table

本机检查
  doctor [--online]               本机自检；--online 另核验网关与目录
  auth login [--device-code] [--replace]
                                  浏览器授权；无桌面时用另一台设备确认
  auth status                     只看本机授权状态
  whoami                          联网核验当前身份和范围
  auth logout [--local]           撤销本次登录再清理本机
  skills list [--agent workbuddy|codex]
                                  列出内置 Skill，检查宿主目录，不写文件
  skills install --agent workbuddy  将配套 Skill 接入 Agent 助手
  skills repair                   恢复缺失的受管文件，不覆盖用户改动
  update [--check]                检查或确认更新程序与已选 Skills

经营查询
  schema [realtime]               查看本人授权目录
  operations +overview            经营概览快捷命令
  query realtime                  同一查询的通用写法

默认查询经营 BI。--demo 使用虚构样例，--dry-run 只预览请求。
默认输出 JSON；--format table 便于阅读。--version 查看程序版本。
使用 laicai-cli <命令> --help 查看选项。不接受密钥或自定义网址。`

const overviewHelp = `经营概览  ·  两种写法使用同一份请求
  laicai-cli operations +overview [--demo | --dry-run] [选项]
  laicai-cli query realtime [--demo | --dry-run] [选项]

  --month YYYY-MM                 自然月，不能和起止日期同用
  --start YYYY-MM-DD --end YYYY-MM-DD
                                  成对提供，含起止日最多 366 天
  --period day|week|month|range   传给 BI 的周期参数
  --store-ids UUID[,UUID...]      来自 schema 的门店，多个用英文逗号分开
  --format json|table             默认 JSON

--demo 仅回放 ` + demo.Month + ` 整月的两家虚构门店，可筛选其中任意一家。
--dry-run 仅校验请求格式，不校验本人权限，不发送请求。
  laicai-cli query realtime --month ` + demo.Month + ` --demo
  laicai-cli operations +overview --start 2026-11-01 --end 2026-11-07 --dry-run`

func help(command string) string {
	switch command {
	case "":
		return usage
	case "doctor":
		return "laicai-cli doctor [--online] [--format json|table]\n默认只做本机检查；--online 先探测网关再核验本人目录。"
	case "auth", "auth status", "auth login", "auth logout":
		return `laicai-cli auth login [--device-code] [--replace]
默认打开本机浏览器。SSH 或无桌面时自动切换设备码，也可用 --device-code 手动指定。
在本人手机或电脑上打开终端提供的经营 BI 地址，输入本次设备码。不要把设备码转发给他人或 Agent 助手。
无持久凭据库且支持安全短会话时，授权最多 15 分钟，到期需本人重验。
laicai-cli auth status               只查看本机记录，不代表实时授权
laicai-cli auth logout [--local]     撤销后退出；--local 只清本机，不撤销服务端授权
授权到期或被撤销时，请本人重新登录。--replace 可主动换发；临时会话提示 SESSION_RESTART_REQUIRED 时请先 auth logout。
激活后会替换同账号原授权（包括 1.x 和其他设备）。核对配对号后再确认。
本人确认设备审计后，向 BI 加密上报安装实例、设备名、可用的 MAC、系统、架构、环境及版本。`
	case "whoami":
		return "laicai-cli whoami [--format json|table]\n查询本人已获授权的角色和门店范围。"
	case "install", "skills", "skills list", "skills install", "skills repair":
		return `首次安装统一使用 npx：https://github.com/lxqy1234/laicai-cli/blob/main/INSTALL.md
laicai-cli skills list [--agent workbuddy|codex]
laicai-cli skills install --agent workbuddy [--migrate] [--dry-run | --yes]
laicai-cli skills repair [--dry-run | --yes]
上次安装中断：先预检，确认后在 npx 命令末尾只加 --recover，不会接着安装。
install 由 npx 引导包调用。--agent 可选一个或两个已支持的 Agent 助手；目前接入共享诊断和经营概览。
--dry-run 预览位置及旧版；--migrate 同意将核对无改动的旧版移出扫描目录并备份。
安装或修复须确认，--yes 表示已确认。不会接管自建目录、导入旧凭据或修改全局 PATH。`
	case "update":
		return `laicai-cli update [--check | --yes] [--format json|table]
--check 只获取版本清单和签名，不下载程序。update 经确认后同步程序与已选 Skills。
--yes 表示已确认；撤回旧版也须明确确认。从 GitHub Releases 获取公开版本，不需登录或经营 BI 凭据。`
	case "schema", "schema realtime":
		return "laicai-cli schema [realtime] [--demo | --dry-run] [--format json|table]\n--demo 查看虚构角色、门店及字段。--dry-run 只预览目录请求，不代表本人权限。"
	case "operations", "operations +overview", "query", "query realtime":
		return overviewHelp
	default:
		return ""
	}
}
