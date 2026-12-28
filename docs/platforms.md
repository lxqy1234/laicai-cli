# 平台、授权与排障

**[正式版 2.1.0](https://github.com/lxqy1234/laicai-cli/releases/tag/v2.1.0) 仅开放 Apple 芯片 Mac 的本机桌面。** 2.0.0 用户可按[安装指南](../INSTALL.md)检查更新，不强制升级。其余平台使用经营 BI 网页，不要拷贝其他设备的账号、凭据或安装目录。下表区分已开放能力和待验收的适配方案。

| 环境 | 开放状态及登录方式 | 凭据与限制 |
|---|---|---|
| Apple 芯片 Mac | **已开放**，由本人在同机默认浏览器核对配对号 | 需要可用的本人 macOS 钥匙串和本机回环。 |
| Windows 10/11 x64、Windows Server x64 | 未开放；待验收本人浏览器授权 | 要求可用的本人交互会话和 Windows 凭据管理器。Server 验收不能替代桌面。 |
| Linux x64 桌面 | 未开放；待验收默认浏览器和桌面凭据库 | 首选本人已解锁的 Secret Service。锁定、超时或读取异常时先修复凭据库。 |
| SSH、云电脑、容器 | 未开放；正式服务没有设备码入口 | 无安全存储或无法保留交互会话时使用经营 BI 网页。 |

Linux ARM64 待实测，Windows ARM64 不在本轮范围。不会让 x64 Node 在 ARM 设备上代装 x64 程序。程序和 Agent 助手必须运行在同一用户环境。不要把安装在个人电脑上的授权复制到远程终端。

## 安装入口和目录

使用 [npx 安装指南](../INSTALL.md) 的固定正式版本命令。首次安装和更新需要访问本项目的 GitHub Releases 与重定向的 GitHub 文件域名。日常查数运行本机 Go 程序，不依赖 Node、Git、Python、Go 工具链或 lark-cli。

| 系统 | 稳定入口 | 安装状态、各版本和旧版备份 |
|---|---|---|
| macOS、Linux | `$HOME/.local/bin/laicai-cli` | `$HOME/.laicai/` |
| Windows | `%LOCALAPPDATA%\Laicai\bin\laicai-cli.exe` | `%LOCALAPPDATA%\Laicai\` |

路径中有空格或中文时使用引号。以下是安装后的检查，不是在未开放平台安装的方法。

```sh
# Bash / Zsh
"$HOME/.local/bin/laicai-cli" doctor --format table
```

```powershell
# PowerShell；执行策略不允许脚本时，可用 npx.cmd，不改变系统执行策略
& "$env:LOCALAPPDATA\Laicai\bin\laicai-cli.exe" doctor --format table
```

```bat
:: CMD
"%LOCALAPPDATA%\Laicai\bin\laicai-cli.exe" doctor --format table
```

- 使用既有的绝对用户目录，包括 Windows 的 `USERPROFILE`、`LOCALAPPDATA` 和可选的 `CODEX_HOME`。安装、更新与运行时需保持一致。不替用户改 PATH、权限或系统设置。安装状态与 Skill 目录需在同一文件系统；检测到链接、目录冲突或非受管改动时停止。
- `XDG_CACHE_HOME` 影响 Linux 缓存与本机协调锁，`XDG_CONFIG_HOME` 不迁移已安装的程序或状态。不要随意切换用户目录来修复登录。
- 仅安装程序时 `--cli-only` 不增加新目标，已有受管 Skill 仍跟随版本。发现旧目录先预览，用户确认后才追加 `--migrate`。合并多个目标时，PowerShell 中写 `--agent "workbuddy,codex"`。非交互环境不得替用户确认迁移、登录或更新。
- 文件被占用时先结束自己的相关操作，再重新预览。保留原备份，勿手删事务文件。若 2.1.0 引导包提示有未完成的安装，按[安装指南](../INSTALL.md)确认后使用独立的 `--recover` 命令，再重新预览。2.0.0 引导包不支持此参数。
- `update --check` 不读取个人凭据。更新必须校验版本、发布序号、签名、平台、大小与摘要；不会自动回退。只有发布方明确撤回问题版本并签发更高序号的策略，更新器才能按策略回退。

## 设备码与短期会话

**当前正式环境未开放设备码。** 以下是待验收的运行方式，仅适用于已明确开启设备码的 CLI 和 BI。不要为了登录而开放公网端口或配置 SSH 转发。

1. 本人在交互式终端执行 `laicai-cli auth login`。没有本机浏览器时自动切换，也可直接用 `laicai-cli auth login --device-code`。不要在 Agent 助手日志、录屏或重定向输出中收取设备码。
2. 本人从自己的手机或电脑打开终端提示的经营 BI 地址，核对来源，登录飞书，手动输入本次 8 位设备码（最多 5 分钟）。核对设备、本人账号、门店范围、授权到期时间和审计说明。不要输入别人发来的码。刷新后需要重新输入；不确定时取消或按 Ctrl+C。
3. 等原终端报告已验证，再用 `laicai-cli whoami` 联网核对。确认页成功不代表激活成功。新授权激活会替换同账号旧凭据；只更新网关配置不延长原有时限。断网后如提示待激活，先运行 `auth login` 恢复，不反复申请。
4. 离开前执行 `laicai-cli auth logout`。仅退出 SSH、关闭容器或清空本机记录不等于撤销。若 `revocationConfirmed` 为 false 或报 `REVOCATION_UNCONFIRMED`，到经营 BI 的「来菜 CLI」页核对是否还有有效的个人授权。

首次申请仅向 BI 提交配对公钥、系统、架构、环境类别、版本和短会话需求。本人确认设备审计前不传设备名、安装实例或 MAC。应用不以设备自报信息代替权限检查。

Linux 明确缺少 Secret Service 时，候选程序优先用本人内核密钥环；内核接口明确不支持时尝试同用户的本机临时内存进程。后者仅使用受保护的 Unix 套接字，不能跨用户、挂载环境或重建后的实例。最长 15 分钟，不能当作长期登录。平台必须允许跨命令保持会话；不支持时使用 BI 网页。不会把凭据改存明文文件。

| 提示或错误码 | 处理方式 |
|---|---|
| `INTERACTIVE_REQUIRED` | 在本人的交互终端运行，不把码传到对话、文件或管道。 |
| `DEVICE_CODE_UNAVAILABLE` | BI 入口未提供设备码，或要求先网页登录。改用可用的本机浏览器授权或 BI 网页；不要复制 Cookie。 |
| `CLI_DEVICE_UNAVAILABLE` | BI 暂时无法保存配对进度。按提示等待；过期后由本人重开。 |
| `KEYRING_MISSING`、`KEYRING_LOCKED`、`KEYRING_TIMEOUT` | 核对本人的登录会话、凭据库可用性与解锁状态。不要关闭系统保护。 |
| `KEYRING_TOO_LARGE` | 凭据超出原生库允许的大小，联系管理员检查签发配置，不手动拆分。 |
| `SESSION_UNAVAILABLE`、`SESSION_UNREADABLE`、`SESSION_CONFLICT` | 环境不能建立短会话或不能唯一核对原身份。停止查数，在 BI 核对有效授权；不要换账号重试。 |
| `SESSION_RESTART_REQUIRED` | 当前短会话不能延长。先确认退出，再用新的设备码由本人登录。 |
| `SHARE_REVOKED`、`SHARE_EXPIRED` | 旧授权不能继续使用，需本人重新验证。失去业务资格则先申请权限。 |

## 代理与证书

npx 先取引导包，Node.js 再取清单和程序，安装后由 Go 连接 GitHub 和 BI。这三步不一定使用同一信任配置。不能关闭 TLS 校验或在报错中粘贴代理账号、请求头与下载跳转链接。

- npm：由企业 IT 核对 [`https-proxy`](https://docs.npmjs.com/cli/v11/using-npm/config/#https-proxy)、[`cafile`](https://docs.npmjs.com/cli/v11/using-npm/config/#cafile) 和严格校验。仅设置 npm 代理不代表后续下载也经过代理。
- 2.1 引导包：如网络要求代理，使用企业提供的 `HTTPS_PROXY` 和适当的 `NO_PROXY`；[Node.js 内置代理](https://nodejs.org/api/http.html#built-in-proxy-support)需要 22.x ≥22.21.0、24.x ≥24.5.0 或更高主版本。只设置 HTTP 代理、仅 npm 代理或运行时不支持代理时会停止。企业 CA 可由 IT 在进程启动前通过 [`NODE_EXTRA_CA_CERTS`](https://nodejs.org/api/cli.html#node_extra_ca_certsfile) 提供 PEM 证书。2.0.0 不具备新版的代理检测，有强制代理要求时先咨询 IT。
- Go 程序：使用系统受信任证书和 [Go 的 HTTPS 代理设置](https://pkg.go.dev/net/http#ProxyFromEnvironment)。内网 BI 是否直连由企业网络策略决定。安装器不会替用户写入代理、证书或系统信任库。
