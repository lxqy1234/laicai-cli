---
name: laicai-shared
description: 检查来菜 CLI 版本、Skill 安装状态和经营 BI 权限，排查登录、授权和查询错误。
---

# 来菜 CLI 诊断

正式版支持 Apple 芯片 Mac 和 Windows x64。CLI 和 Agent 助手应使用同一系统账号。其他平台或无法使用本机浏览器时，请使用经营 BI 网页。

## 本机检查

找不到命令或 PATH 指向旧版时，用下表中的完整入口替换 `laicai-cli`，保留引号和后续参数。

| 终端 | 命令入口 |
|---|---|
| macOS · Bash / Zsh | `"$HOME/.local/bin/laicai-cli"` |
| Windows · PowerShell | `& "$env:LOCALAPPDATA\Laicai\bin\laicai-cli.exe"` |
| Windows · CMD | `"%LOCALAPPDATA%\Laicai\bin\laicai-cli.exe"` |

- `laicai-cli doctor`：检查程序、协议、Skill 版本和命令路径。
- `laicai-cli skills list`：查看目标助手的 `targets[].existing`。目录中有同名项不代表助手已加载 Skill，需在新会话中确认。

仅做自检时，无需登录或联网。

## 授权

| 需要确认的内容 | 命令 |
|---|---|
| 本机登录记录 | `laicai-cli auth status` |
| 当前身份和权限范围 | `laicai-cli whoami` |
| 可访问的数据集和门店 | `laicai-cli schema` |
| 经营概览权限 | `laicai-cli schema realtime` |

按需选择一条，无需在每次查询前逐项检查。仅在明确要求演示时使用 `laicai-cli schema --demo`，注明这是虚构目录。

未登录、授权过期或被撤销时，先停止查询。请本人在终端运行 `laicai-cli auth login`，在浏览器核对飞书账号、配对号、门店范围和有效期。待激活时可用同一命令恢复。

新授权会替换同一账号的原授权，包括其他设备和旧版。Agent 助手不代为确认，不收集或转发配对号、链接和凭据。

凭据库锁定或访问超时时，请本人先解锁 macOS 钥匙串，或确认 Windows 当前用户可访问凭据管理器。

用户要求退出时运行 `laicai-cli auth logout`。若 `revocationConfirmed` 为 `false` 或收到 `REVOCATION_UNCONFIRMED`，请到经营 BI 核对。`laicai-cli auth logout --local` 只清除本机记录，不撤销服务端授权。

## 查询失败

- 权限不足：在经营 BI 核对权限。收到 `SHARE_REVOKED` 时请本人重新验证。
- 402、429 或 503：按 `recovery.action` 处理。`wait` 表示至少等待 `recovery.retryAfterSeconds` 指定的秒数；`contact_admin` 表示联系管理员。不要自动重试、换账号或重新登录。
- 退出码 42：当前版本停用。用 `laicai-cli update --check` 检查更新，请用户确认后再升级。
