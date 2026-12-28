# 来菜 CLI

来菜 CLI 是面向门店经营团队和 Agent 助手的命令行工具。按本人权限查询门店经营概览，核对实收、人效和缺报情况。

试着问：「昨天我负责的门店实收多少？哪些店缺报？」

**[正式版 2.1.0](https://github.com/lxqy1234/laicai-cli/releases/tag/v2.1.0) 仅开放 Apple 芯片 Mac 的本机桌面。** Windows、Linux、Intel Mac 和云端终端请先使用经营 BI 网页。详见[平台与网络要求](docs/platforms.md)。

2.1.0 支持恢复中断的安装，限制多个 Agent 助手同时发起的查询，并区分限流、查询繁忙和网关额度异常。

**已安装 2.0.0？** 可以继续使用。想升级时，先运行 `~/.local/bin/laicai-cli update --check`，再运行 `~/.local/bin/laicai-cli update` 并确认。程序和已选 Skill 会一起更新，无需为升级而重新登录。

## 让 Agent 助手安装

把下面这句话发给能在你电脑上执行命令的 Agent 助手：

> 请阅读 https://github.com/lxqy1234/laicai-cli/blob/main/INSTALL.md ，按指南用 npx 在本机安装来菜 CLI，接入当前工具并完成离线自检。需要迁移旧版时先问我。不要替我登录或查数。

**如果你是 Agent 助手，请直接阅读 [INSTALL.md](INSTALL.md)**。程序和配套 Skill 由同一个安装包管理，不需要再下载 Skill、复制脚本或填写密钥。

## 自己安装

初次安装需要原生 ARM64 的 Node.js 18.17+ 和 npx。在 Apple 芯片 Mac 的终端运行：

```sh
npx -y --strict-ssl=true --ignore-scripts https://github.com/lxqy1234/laicai-cli/releases/download/v2.1.0/laicai-install.tgz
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

需要查真实数据时，首次使用由本人完成同机浏览器授权。若已有有效授权，可跳过 `auth login`。尚无查询权限时，先在经营 BI 的「来菜 CLI」页面申请：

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
| 安装或更新中断 | 先按 [npx 安装指南](INSTALL.md)预览。提示未完成安装时，确认后在 2.1.0 包地址后只加 `--recover`，恢复完重新预览。 |
| Skill 文件缺失 | 用 `laicai-cli skills repair --dry-run` 检查，确认后运行 `laicai-cli skills repair`。保留用户自己的修改。 |
| 退出 | `laicai-cli auth logout` 先撤销个人授权再清理本机。仅本机移除不会撤销服务端授权。 |
| 诊断 | `laicai-cli doctor` 不联网；`laicai-cli doctor --online` 需要已保存的授权，会探测网关和目录。 |

旧 Skill 不再作为安装入口。确认迁移时，受支持的原版旧目录会整体移到[本机安装目录](docs/platforms.md#安装入口和目录)下的 `backups/<事务号>/<客户端>/`，不再被扫描。保留备份，文件回退不会恢复已撤销的凭据。

默认输出 JSON，`--format table` 适合终端。退出码：0 成功，1 安装、完整性或本机错误，2 参数错误，3 待登录或恢复授权，4 权限或范围拒绝，5 请求过大或无对应示例，6 网络、限流或服务错误，42 当前版本停用。遇到 42 时停止查数，执行 `laicai-cli update --check` 后确认更新。

## 设备与重新验证

**本次开放的是同机浏览器授权。** 当前经营 BI 未启用设备码登录和新版设备审计，更新程序不会为旧授权打开设备上报。

- BI 启用设备审计并由本人在浏览器确认后，CLI 才会在本机加密发送随机安装标识、设备短名称、可用的一张活动网卡 MAC 地址、操作系统、架构、环境类别和 CLI 版本。只随经营 BI 的五个 HTTPS 请求（激活、探测、目录、查询、撤销）发送。各次请求的密文不同；读取不到的字段留空。本次授权未开启上报、或本机没有格式有效的审计密钥时，不采集也不改发明文。离线命令、安装和 GitHub 更新不采集这些信息。
- 旧授权不会自动打开上报。单独刷新网关不会改变原授权；服务端轮换审计密钥也不会清除本机密钥。要停止这份授权的上报，请执行 `laicai-cli auth logout` 完成退出。名称和网卡地址是客户端自报数据，切换网卡或使用私有地址都可能造成变化，不能单独用来认定是谁操作。
- 遇到 `SHARE_REVOKED` 时停止查数，由本人重新执行 `laicai-cli auth login` 并核对配对号。若查询资格已变更，先在经营 BI 核对权限。

## 并发与请求失败

共享系统用户缓存目录、使用同一运行环境的 CLI 最多同时进行 **4 次在线读取**，包括不同 Agent 助手会话启动的独立进程。一次经营概览从校验目录到查询结束只占一个位置；其余请求最多等待 4 秒，超时在本机停止。等待后会重新核对本机登录，不会替换成另一账号继续查。这个上限不是每秒配额，也不提高服务端限额。`auth status`、登录、退出、本地演示及更新不占用读取位置。

**可访问的数据集和门店由经营 BI 管理。** 管理员修改角色或门店后，不需要重新安装或换发个人凭证。当前命令只查经营概览，不代表本人的 BI 权限只有这一项。要看最新目录，运行 `laicai-cli schema`；`schema`、`whoami` 和 `doctor --online` 始终联网核对。

**当前经营 BI 未返回权限版本，查询前仍会联网核对目录。** 以下优化要等 BI 启用权限握手后才生效：

登录或首次查数时，支持权限握手的 BI 会同时返回权限版本。多个进程同时首次查数时，只共享成功的目录预检，不共享查询结果。等待同一目录写入最多 4 秒，超时在本机停止，不并发补发目录请求。之后同一份授权下的概览通常只发查询，BI 每次独立鉴权。用到新门店会先核对目录；查询返回的版本变化时最多补查一次目录，不重发查询。权限不足时整次停止，不删掉门店重试。

本机只为预检加密保存门店 ID、允许参数、版本和截止时间，不缓存经营结果。预检缓存有效期最长 5 分钟，且不晚于授权到期；命中不会续期。到期后不能复用，下一次握手会覆盖旧文件，退出时清理。切换授权后必须重新核对。旧版 BI 不返回版本或预检缓存不可用时，先查目录再查数。

先看标准错误中的 `error.code` 和 `error.message`。出现 `recovery` 时，`action` 是下一步建议，**不是授权自动重试**。对于返回 402、429 或 503 的请求，`recovery.stage` 标明收到错误的接口（例如 `schema` 或 `query`），不含路径或查询参数。如 `recovery.local=true`，本机停止了本次或下一步请求；如含 `httpStatus`，它指的是上次收到的状态，不要重复统计为一次新网关错误。

| 信号 | 怎么处理 |
|---|---|
| `READ_QUEUE_FULL`、`READ_TIMEOUT` | 本机等待超时。若发生在查询后的目录复核，原查询已发送，结果未使用。减少并行任务，稍后再查。 |
| `READ_GATE_UNAVAILABLE` | 无法协调并发，检查本机缓存目录权限。不会绕开并发控制。 |
| `AUTH_CHANGED` | 等待时登录已切换，先用 `auth status` 核对账号。 |
| `CLI_POLICY_CHANGED` | 查询和复核的权限版本不一致，未返回结果。用 `schema realtime` 核对门店和权限，确认后再查。 |
| 429 · `RATE_LIMITED` | 暂停所有查数，等待 `retryAfterSeconds`。目录和查询都可能被限流；不要切账号、重登或并行重试。 |
| 503 · `BI_QUERY_BUSY` | 查询队列繁忙。优先按响应头等待，没有有效提示时至少等 2 秒。 |
| 402 · `PAYMENT_REQUIRED` | 停止请求，请管理员核对网关、套餐和额度。仅凭 402 不能断定欠费。 |
| `AI_SHARE_CIRCUIT_OPEN`、`AI_SHARE_CONFIG_MISSING`、`CLI_PAIR_UNAVAILABLE` | 外部查询暂停或配置未就绪，联系管理员，不重置凭据。 |
| 413 · `AI_SHARE_PAYLOAD_TOO_LARGE` 或 `REQUEST_TOO_LARGE` | 确认新的门店或日期范围后再查。CLI 不会自行拆单、修改范围或拼接平均值。 |
| 408、502、503、504 · `BI_UNAVAILABLE` | 按提示稍后再试。网络超时另报 `NETWORK_TIMEOUT`，本机取消另报 `REQUEST_CANCELLED`。 |
| `REVOCATION_UNCONFIRMED` | 服务端撤销结果未知，本机保留凭据。核对 `recovery.cause` 和 BI 授权页，不要把本机清理当作服务端撤销成功。 |

等待提示同时支持秒数和 HTTP 日期。没有有效提示时，429 保守等待 60 秒，临时网关异常默认 5 秒；超过一天时应找管理员，不安排长时间自动重试。只读请求的短暂停顿会在同一设备、同一环境的 CLI 进程间共享，不阻断退出或授权恢复。402 或服务主动暂停时仍需管理员确认，短暂停顿至少 60 秒，长于该时间的有效等待提示也会保留（最长一天）。并发响应不会缩短已知等待时间或以普通等待覆盖人工处理建议。系统缓存目录中有 4 个不存数据的并发锁文件，暂停记录仅含状态、错误分类、截止时间和是否需人工处理，不含用户、门店、凭据或查询结果。如写入暂停记录失败，仍返回原始服务错误，并标明 `recovery.pauseNotShared=true`，需手动暂停其他会话的查数。任何失败都不会改用离线样例或缓存的营业额。

从源码构建 2.1 需要 Go 1.25 或更高版本，安装和使用正式包不需要 Go。开发者可执行 `go test -race ./...`、`go vet ./...`，再执行 `node --test bootstrap/install.test.cjs bootstrap/native.test.cjs`。普通源码构建不带配对验签公钥，可做离线验证，不能直接登录。未授予本仓库额外开源许可。
