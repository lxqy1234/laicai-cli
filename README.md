# 来菜 CLI

用 WorkBuddy 或终端查询本人有权查看的门店经营概览。**软件公开下载，经营数据不公开。** GitHub 只提供程序、Skill 和更新。授权与查数直连经营 BI，不向 GitHub 提交飞书身份、门店查询或业务凭据。

**桌面正式版 2.0.0，适用于 Apple 芯片 Mac。** Intel Mac 和 Windows 暂无已验收的安装包。经营 BI 的正式授权需单独开通；在此之前可做自检和离线演练，不能登录查真实数据。

## 用一条命令安装

在 WorkBuddy 新建对话，请它在本机终端运行：

```sh
npx -y --strict-ssl=true --ignore-scripts https://github.com/lxqy1234/laicai-cli/releases/download/v2.0.0/laicai-install.tgz
```

这条命令需要 Node.js 18.17 或更高版本和 npx。引导包直接从 GitHub Release 获取，无第三方运行时依赖，不用 Git、Go、Python 或 lark-cli。它验证签名清单，核对平台、文件大小和摘要，再交给原生程序安装。平时查数和更新直接使用 Go 程序，不再经过 npm。

- 默认先选已安装的 WorkBuddy，其次是 Codex；都没检测到时只安装 CLI。可在命令末尾加 `--agent workbuddy`、`--agent codex`、`--agent workbuddy,codex` 或 `--cli-only`。已有安装会保留已接入的客户端。
- 想先看位置就加 `--dry-run`。检测到受管的 1.x 时，确认备份后再加 `--migrate`；不会自动导入旧凭据。旧文件被修改或遇到同名自建目录时停止，不强行覆盖。
- 登录是单独的选择。安装默认不登录，服务已开通时可以加 `--login`，再由本人在浏览器核对账号和配对号。
- 没有 Node.js 时，从[正式版 Release](https://github.com/lxqy1234/laicai-cli/releases/tag/v2.0.0)下载 `laicai-cli-darwin-arm64`，按[验包说明](docs/verification.md)核验后执行 `chmod +x ./laicai-cli-darwin-arm64`、`./laicai-cli-darwin-arm64 install --agent workbuddy`，核对位置后确认。清单已独立签名，程序未做 Apple 开发者签名或公证。不要绕过系统安全提示。

程序入口是 `~/.local/bin/laicai-cli`，版本目录和安装记录在 `~/.laicai/`。不改全局 PATH。若客户端找不到命令，请先执行 `~/.local/bin/laicai-cli --version`，在新会话中核实是否识别了 Skill。

安装时如果看到证书错误，请检查终端网络与信任链，保留命令中的 `--strict-ssl=true`。不要关掉 HTTPS 校验，也不要把包含凭证的环境变量、下载跳转地址或个人授权信息贴到会话中。

## 第一次使用

不用登录即可检查本机和演练：

```sh
laicai-cli doctor --format table
laicai-cli skills list --agent workbuddy
laicai-cli operations +overview --demo --month 2026-11 --format table
laicai-cli operations +overview --start 2026-11-01 --end 2026-11-07 --period range --dry-run
```

在 WorkBuddy **新建会话**，试问：「用来菜 2026 年 11 月离线示例，比较两家店的实收和人效，说明哪家没有有效目标。」演示只包含虚构门店。`--dry-run` 只预览请求，不检查业务权限；两者互斥。真实查询失败不会改用示例回答。

业务服务开通后，由本人完成授权：

```sh
laicai-cli auth login
laicai-cli auth status
laicai-cli whoami
laicai-cli schema realtime
laicai-cli operations +overview --month 2026-11 --format table
```

浏览器内核对飞书账号、门店、有效期和本机配对号。号码不一致或不是本人发起就取消。网关认证与个人授权分开保存在系统凭据库，不要把任何密钥发给 AI。新个人授权激活后，同账号原授权会失效，包括其他设备和旧版。仅更新网关配置不会换发个人授权。`auth status` 是本机状态，`whoami` 才会联网核对。

## 查数边界

`operations +overview` 和 `query realtime` 是同一查询，任选一种即可。支持自然月或成对的起止日期（含首尾，最长 366 天），以及用英文逗号分隔的 `--store-ids`。先在 `schema realtime` 核对门店 ID。混入未授权门店会整单拒绝。不要把缺报当零，汇总口径见[指标说明](skills/laicai-operations/references/metrics.md)。

经营概览的汇总实收按门店相加，达成率和人效分别取有效门店的平均值。没有有效目标的门店不算作 0% 或未达标。单店桌均按各日开台数加权；`summary.at` 和 `summary.tb` 分别是各店桌均、开台数的平均值，不是合并所有订单后重算的桌均和开台总数。

只安装 [laicai-shared](skills/laicai-shared/SKILL.md) 和 [laicai-operations](skills/laicai-operations/SKILL.md)。[菜品](skills/laicai-dishes/SKILL.md)、[顾客反馈](skills/laicai-customer/SKILL.md)、[人力成本](skills/laicai-labor/SKILL.md)、[稽核](skills/laicai-audit/SKILL.md)四份说明随源码提供，尚未接入对应业务查询。

## 更新、恢复与退出

| 需要做什么 | 命令或操作 |
|---|---|
| 检查正式版本 | `laicai-cli update --check` 只获取 GitHub 最新正式版清单与签名，不下载程序，不读取个人授权。 |
| 安装更新 | 终端运行 `laicai-cli update`，确认后一起切换程序和已选 Skill。WorkBuddy 中先检查，获准后才执行 `laicai-cli update --yes`。不会在普通查数时更新。 |
| 查看或修复中断 | `laicai-cli skills repair --dry-run` 检查缺失文件。运行 `laicai-cli skills repair` 确认恢复，再重试上一步。若入口损坏可使用获准的同版本原生程序。 |
| 退出 | `laicai-cli auth logout` 先撤销个人授权再清理本机。仅本机移除不会撤销服务端授权。 |
| 诊断 | `laicai-cli doctor` 不联网；`laicai-cli doctor --online` 需要已保存的授权，会探测网关和目录。 |

1.x 原版 1.3.2 / 1.4.0 四文件或八文件目录会整体备份到 `~/.laicai/backups/<事务号>/<客户端>/`，不再被扫描。保留备份，文件回退不会恢复已撤销的凭据。

默认输出 JSON，`--format table` 适合终端。退出码：0 成功，1 安装、完整性或本机错误，2 参数错误，3 待登录或恢复授权，4 权限或范围拒绝，5 请求过大或无对应示例，6 网络、限流或服务错误，42 当前版本停用。遇到 42 时停止查数，执行 `laicai-cli update --check` 后确认更新。

开发者可用 Go 1.24 或更高版本执行 `go test -race ./...`、`go vet ./...`，再执行 `node --test bootstrap/install.test.cjs`。普通源码构建不带配对签发公钥，可做离线验证，不能直接登录。未授予本仓库额外开源许可。
