---
name: laicai-shared
description: 检查来菜 CLI 的版本、Agent 助手对 Skill 的识别、登录与权限，排查设备码配对、授权失效和无法查数。
---

# 来菜 CLI 诊断

## 找到正确的程序

正式版 2.0.0 只开放 Apple 芯片 Mac。Windows、Linux、设备码和短期会话是 2.1 候选功能；未提供对应签名包时用经营 BI 网页。

在与 Agent 助手相同的设备和系统用户下运行。找不到命令或 PATH 指向旧版时，用以下完整入口替换 `laicai-cli`，保留引号，不改 PATH：

- Bash / Zsh：`"$HOME/.local/bin/laicai-cli"`
- PowerShell：`& "$env:LOCALAPPDATA\Laicai\bin\laicai-cli.exe"`
- CMD：`"%LOCALAPPDATA%\Laicai\bin\laicai-cli.exe"`

`laicai-cli doctor` 离线区分程序、协议、Skill 版本和 PATH。`laicai-cli skills list` 看目标的 `targets[].existing`；内置、已安装和新会话实际识别是三件事。只做自检时到此为止。

## 按问题核对授权

- `laicai-cli auth status` 只看本机。联网核实身份用 `laicai-cli whoami`，查看本人最新目录用 `laicai-cli schema`，只核对经营概览权限用 `laicai-cli schema realtime`。按需选一条，不在每次查数前重复执行。仅明确要求演示时用 `laicai-cli schema --demo`，标明虚构样例不代表本人权限。
- 未登录、过期或被注销（`SHARE_REVOKED`）时停止查数。请本人在交互终端运行 `laicai-cli auth login`，核对飞书账号、配对号、门店范围和有效期再确认。新授权激活会替换同账号原授权，包括其他设备和旧版。若提示待激活，用同一命令恢复。
- 无浏览器且 CLI 与 BI 均支持时，由本人运行 `laicai-cli auth login --device-code`，在自己的手机或电脑打开终端显示的 BI 地址，亲自输入本次 8 位设备码（最多 5 分钟），核对设备和审计说明。以原终端报告成功为准。非交互环境不发起登录。Agent 助手不代收、记录或转发配对码、链接或凭据，不代确认，不读取旧凭据或手拼认证头。
- Linux 缺少 Secret Service 时，仅在支持安全短会话的环境使用，最长 15 分钟，到期本人重验。凭据库锁定或超时先恢复凭据库，不改存明文。`SESSION_RESTART_REQUIRED` 时先退出再重新配对。
- 退出用 `laicai-cli auth logout`。`--local` 只清本机；若 `revocationConfirmed` 为 false 或报 `REVOCATION_UNCONFIRMED`，到 BI 核对撤销结果。

## 失败时停止，不自动重试

权限不足先在 BI 核对。429 或 503 繁忙按 `recovery.retryAfterSeconds` 等待；402 或 `contact_admin` 请管理员核查。不要切账号、重登或并行重试。退出码 42 表示当前版本停用，用 `laicai-cli update --check` 检查，由用户确认更新。
