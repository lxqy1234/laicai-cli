# 来菜 CLI

来菜 CLI 是面向门店经营团队和 Agent 助手的命令行工具。按本人权限查询门店经营概览，核对实收、人效和缺报情况。

试着问：「昨天我负责的门店实收多少？哪些店缺报？」

**当前版本 2.0.0 · Apple 芯片 Mac · Node.js 18.17+ 和 npx。** Windows、Intel Mac 和云端终端暂不支持安装，请使用经营 BI 网页。

## 让 Agent 助手安装

把下面这句话发给能在你电脑上执行命令的 Agent 助手：

> 请阅读 https://github.com/lxqy1234/laicai-cli/blob/main/INSTALL.md ，按指南用 npx 在本机安装来菜 CLI，接入当前工具并完成离线自检。需要迁移旧版时先问我。不要替我登录或查数。

**如果你是 Agent 助手，请直接阅读 [INSTALL.md](INSTALL.md)**。程序和配套 Skill 由同一个安装包管理，不需要再下载 Skill、复制脚本或填写密钥。

## 自己安装

在 Mac 终端运行：

```sh
npx -y --strict-ssl=true --ignore-scripts https://github.com/lxqy1234/laicai-cli/releases/download/v2.0.0/laicai-install.tgz
```

安装程序可自动配置 Skill，目前优先识别 WorkBuddy，其次是 Codex。都没检测到时只装命令行程序。可在命令末尾加 `--agent workbuddy` 或 `--agent codex` 指定目标，先加 `--dry-run` 可以预览。遇到旧版先核对备份提示，确认后才加 `--migrate`，不导入旧凭据。

安装成功后新建对话。如果终端找不到 `laicai-cli`，使用 `~/.local/bin/laicai-cli`。安装程序不修改全局 PATH。日常查数和更新不需要 Node、Python、Git、Go 或 lark-cli。

GitHub 只分发程序、Skill 和更新，**下载成功不等于取得数据权限**。登录和查数直连经营 BI。安装包会验证发布清单签名、平台、大小和摘要，详见[验包说明](docs/verification.md)。遇到网络或证书错误请排查网络与信任链，不要关闭 HTTPS 校验或绕过系统安全提示。

## 第一次使用

不用登录即可检查本机和演练：

```sh
laicai-cli doctor --format table
laicai-cli skills list --agent workbuddy
laicai-cli operations +overview --demo --month 2026-11 --format table
laicai-cli operations +overview --start 2026-11-01 --end 2026-11-07 --period range --dry-run
```

与 Agent 助手**新建会话**，试问：「用来菜 2026 年 11 月离线示例，比较两家店的实收和人效，说明哪家没有有效目标。」演示只包含虚构门店。`--dry-run` 只预览请求，不检查业务权限；两者互斥。真实查询失败不会改用示例回答。

需要查真实数据时，由本人完成浏览器授权。尚无查询权限时，先在经营 BI 的「来菜 CLI」页面申请：

```sh
laicai-cli auth login
laicai-cli auth status
laicai-cli whoami
laicai-cli schema realtime
laicai-cli operations +overview --month 2026-11 --format table
```

浏览器内核对飞书账号、门店、有效期和本机配对号。号码不一致或不是本人发起就取消。网关认证与个人授权分开保存在系统凭据库，不要把任何密钥发给 Agent 助手。新个人授权激活后，同账号原授权会失效，包括其他设备和旧版。仅更新网关配置不会换发个人授权。`auth status` 是本机状态，`whoami` 才会联网核对。

## 查数边界

`operations +overview` 和 `query realtime` 是同一查询，任选一种即可。支持自然月或成对的起止日期（含首尾，最长 366 天），以及用英文逗号分隔的 `--store-ids`。先在 `schema realtime` 核对门店 ID。混入未授权门店会整单拒绝。不要把缺报当零，汇总口径见[指标说明](skills/laicai-operations/references/metrics.md)。

经营概览的汇总实收按门店相加，达成率和人效分别取有效门店的平均值。没有有效目标的门店不算作 0% 或未达标。单店桌均按各日开台数加权；`summary.at` 和 `summary.tb` 分别是各店桌均、开台数的平均值，不是合并所有订单后重算的桌均和开台总数。

只安装 [laicai-shared](skills/laicai-shared/SKILL.md) 和 [laicai-operations](skills/laicai-operations/SKILL.md)。[菜品](skills/laicai-dishes/SKILL.md)、[顾客反馈](skills/laicai-customer/SKILL.md)、[人力成本](skills/laicai-labor/SKILL.md)、[稽核](skills/laicai-audit/SKILL.md)四份说明随源码提供，尚未接入对应业务查询。

## 更新、恢复与退出

| 需要做什么 | 命令或操作 |
|---|---|
| 检查正式版本 | `laicai-cli update --check` 只获取 GitHub 最新正式版清单与签名，不下载程序，不读取个人授权。 |
| 安装更新 | 终端运行 `laicai-cli update`，确认后一起切换程序和已选 Skill。Agent 助手应先检查，获准后才执行 `laicai-cli update --yes`。不会在普通查数时更新。 |
| 查看或修复中断 | `laicai-cli skills repair --dry-run` 检查缺失文件。运行 `laicai-cli skills repair` 确认恢复，再重试上一步。若入口损坏，请参考 [npx 安装指南](INSTALL.md)重新预检。 |
| 退出 | `laicai-cli auth logout` 先撤销个人授权再清理本机。仅本机移除不会撤销服务端授权。 |
| 诊断 | `laicai-cli doctor` 不联网；`laicai-cli doctor --online` 需要已保存的授权，会探测网关和目录。 |

旧 Skill 不再作为安装入口。确认迁移时，受支持的原版旧目录会整体备份到 `~/.laicai/backups/<事务号>/<客户端>/`，不再被扫描。保留备份，文件回退不会恢复已撤销的凭据。

默认输出 JSON，`--format table` 适合终端。退出码：0 成功，1 安装、完整性或本机错误，2 参数错误，3 待登录或恢复授权，4 权限或范围拒绝，5 请求过大或无对应示例，6 网络、限流或服务错误，42 当前版本停用。遇到 42 时停止查数，执行 `laicai-cli update --check` 后确认更新。

开发者可用 Go 1.24 或更高版本执行 `go test -race ./...`、`go vet ./...`，再执行 `node --test bootstrap/install.test.cjs`。普通源码构建不带配对签发公钥，可做离线验证，不能直接登录。未授予本仓库额外开源许可。
