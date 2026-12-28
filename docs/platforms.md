# 平台与常见问题

[来菜 CLI 2.1.0](https://github.com/lxqy1234/laicai-cli/releases/tag/v2.1.0) 支持 **Apple 芯片 Mac**。登录需要同一台 Mac 上的浏览器、可用的 macOS 钥匙串和本机回环连接。当前不支持设备码登录。Intel Mac、Windows、Linux、SSH 和云端环境请使用经营 BI 网页。

[安装](../INSTALL.md) · [代理与证书](#代理与证书) · [登录与退出](#登录与退出) · [查询错误](#查询错误) · [数据与隐私](#数据与隐私)

## 安装入口和目录

| 位置 | 内容 |
|---|---|
| `~/.local/bin/laicai-cli` | 命令入口 |
| `~/.laicai/` | 已安装版本及配置 |
| `~/.laicai/backups/` | 迁移前的旧版 Skill 备份 |

安装程序不修改全局 PATH。找不到命令或版本不对时，请在运行 Agent 助手的系统账号下检查：

```sh
"$HOME/.local/bin/laicai-cli" doctor --format table
```

- **找不到 Skill**：确认 Agent 助手和 CLI 使用同一用户目录。自定义了 `CODEX_HOME` 时，安装和使用时应保持一致。缺少文件可先运行 `laicai-cli skills repair --dry-run`，确认后再运行 `laicai-cli skills repair`。
- **安装中断**：保留安装目录和备份。按[中断恢复](../INSTALL.md#中断恢复)处理，再重新预览。
- **目录冲突或文件占用**：先结束自己的相关操作，核对目录权限、符号链接和本地修改。安装目录和 Skill 目录须在同一文件系统。

## 代理与证书

安装和更新需要访问 GitHub Releases 及其附件下载域名。若 npx 能下载引导包，但后续下载失败，请按出错的阶段检查：

| 阶段 | 检查项 |
|---|---|
| npx 下载引导包 | npm 的 [`https-proxy`](https://docs.npmjs.com/cli/v11/using-npm/config/#https-proxy) 和 [`cafile`](https://docs.npmjs.com/cli/v11/using-npm/config/#cafile) |
| 引导包下载程序 | Node.js 的 [`HTTPS_PROXY`、`NO_PROXY`](https://nodejs.org/api/http.html#built-in-proxy-support) 和 [`NODE_EXTRA_CA_CERTS`](https://nodejs.org/api/cli.html#node_extra_ca_certsfile) |
| CLI 更新或查询 | 系统信任的证书和 [Go 的代理设置](https://pkg.go.dev/net/http#ProxyFromEnvironment) |

使用企业代理时，请配置 `HTTPS_PROXY`，并使用 Node.js 22.21.0+（22.x）或 24.5.0+。只设置 npm 代理或 `HTTP_PROXY` 时，引导包会停止下载。

企业证书须在启动 Node.js 前配置。请保留 HTTPS 证书校验；联系 IT 时隐去代理账号、请求头和临时下载地址。

## 登录与退出

`laicai-cli auth status` 只显示本机记录。`laicai-cli whoami` 联网核对身份，`laicai-cli schema realtime` 查看经营概览权限。

| 提示 | 处理方式 |
|---|---|
| `KEYRING_LOCKED`、`KEYRING_MISSING`、`KEYRING_TIMEOUT` 或 `KEYRING_UNAVAILABLE` | 确认登录的是本人系统账号，解锁钥匙串后再试。 |
| 待激活、`SHARE_EXPIRED` 或 `SHARE_REVOKED` | 本人运行 `laicai-cli auth login` 恢复或重新配对。权限有变化时先到经营 BI 核对。 |
| `AUTH_CHANGED` | 等待期间本机授权发生变化，先确认当前账号。 |
| `REVOCATION_UNCONFIRMED` 或 `revocationConfirmed: false` | 到经营 BI 的「来菜 CLI」页核对授权。仅清除本机记录（`auth logout --local`）不会撤销服务端授权。 |

## 查询错误

先看标准错误中的 `error.code` 和 `error.message`。若返回 `recovery.action`，优先按该字段处理：`wait` 表示至少等待 `recovery.retryAfterSeconds` 指定的秒数；`contact_admin` 表示需联系管理员。

| 提示 | 处理方式 |
|---|---|
| 402 · `PAYMENT_REQUIRED` | 暂停请求，请管理员核对网关配置、套餐或额度。402 本身不能说明欠费。 |
| 429 · `RATE_LIMITED` | 暂停其他会话的查询。没有有效等待提示时，默认等待 60 秒。 |
| 503 · `BI_QUERY_BUSY` | 查询繁忙。没有有效等待提示时，默认等待 2 秒。 |
| 503 · 服务暂停或配置缺失 | 联系管理员确认恢复。重新登录无法修复配置。 |
| `BI_UNAVAILABLE`、`NETWORK_TIMEOUT` | 检查服务或网络状态，按提示稍后再试。 |
| 413 · 请求或结果过大 | 确认新的日期或门店范围后再查。分批结果中的均值不能直接相加。 |
| `READ_QUEUE_FULL`、`READ_TIMEOUT` | 减少并行查询。若在目录复核时超时，查询可能已经发出。 |
| `READ_GATE_UNAVAILABLE` | 检查当前用户的缓存目录权限。 |
| `CLI_POLICY_CHANGED`、范围被拒绝 | 用 `schema realtime` 核对最新权限，确认范围后再查。 |
| 退出码 42 | 当前版本已停用。用 `laicai-cli update --check` 检查更新。 |

同一用户环境最多同时执行 4 次在线读取，其他请求最多等待 4 秒。各会话共享暂停状态，登录和退出不受此限制。`recovery.local=true` 表示本机拦下了请求；`recovery.pauseNotShared=true` 表示需手动暂停其他会话。

### 退出码

`0` 成功，`1` 本机或安装错误，`2` 参数错误，`3` 需要登录或恢复授权，`4` 权限不足，`5` 请求过大或无对应示例，`6` 网络、限流或服务错误，`42` 当前版本已停用。

## 数据与隐私

- 查询范围由经营 BI 管理，每次请求均校验权限。查询前，CLI 会联网核对目录，不缓存经营结果。
- 登录凭据保存在 macOS 钥匙串。BI 请求携带程序与协议版本。正式服务目前未启用设备审计。只有在服务启用、本人确认且授权含有效审计密钥时，CLI 才会按授权范围采集设备信息，加密后随 BI 请求发送。
- 审计字段包括设备短名称、可用的一张网卡 MAC 地址和操作系统。扩展授权还包括随机安装标识、架构、运行环境和程序版本。获取不到的名称或 MAC 留空；这些信息不能单独证明操作者身份。
- 升级不扩大原授权范围。安装、离线命令和 GitHub 更新不发送设备审计信息。要终止授权，请运行 `laicai-cli auth logout` 并确认撤销成功。
