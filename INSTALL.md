# 来菜 CLI 安装指南

将[安装请求](README.md#让-agent-助手安装)发给 Agent 助手，由助手在本机按以下步骤操作。

用户只要求安装时，完成离线自检即可。不要添加 `--login` 或运行 `laicai-cli doctor --online`。登录由本人确认，查询经营数据需由用户另行提出。

## 1. 检查现有安装

[2.1.2](https://github.com/lxqy1234/laicai-cli/releases/tag/v2.1.2) 支持 **Windows x64** 和 **Apple 芯片 Mac**。请在用户本人的桌面会话中操作，使用与 Agent 助手相同的系统账号。其他平台请使用经营 BI 网页。

先检查下表中的程序是否存在。执行下文以 `laicai-cli` 开头的命令时，用对应终端的完整入口替换命令名。保留引号和 PowerShell 的 `&`。

| 终端 | 完整入口 |
|---|---|
| Windows · PowerShell | `& "$env:LOCALAPPDATA\Laicai\bin\laicai-cli.exe"` |
| Windows · CMD | `"%LOCALAPPDATA%\Laicai\bin\laicai-cli.exe"` |
| macOS · Bash 或 Zsh | `"$HOME/.local/bin/laicai-cli"` |

如果程序已存在，先检查版本和安装状态：

```sh
laicai-cli --version
laicai-cli doctor
```

- **已安装所需版本和 Skill**：直接进行[离线自检](#3-离线自检)。
- **升级**：运行 `laicai-cli update --check`，向用户说明当前版本和目标版本。用户确认后执行 `laicai-cli update --yes`，再自检。升级同步更新已接入的 Skill，不要求重新登录。
- **首次安装、添加助手或遇到 `RECOVERY_REQUIRED`**：继续第 2 步。已有更高版本时不要用旧包覆盖。

## 2. 预览与安装

检查 Node.js 版本、进程架构和本机架构：

```sh
node -p "process.platform + '-' + process.arch + ' ' + require('node:os').machine() + ' ' + process.version"
```

首次安装需要 Node.js 18.17+ 和 npx。

| 设备 | Node.js 平台 | 检查 npx |
|---|---|---|
| Windows x64 | `win32-x64`，不支持 ARM 上的 x64 模拟 | `npx.cmd --version` |
| Apple 芯片 Mac | `darwin-arm64`，不支持以 `darwin-x64` 运行 | `npx --version` |

架构不符或缺少依赖时，停止并告知用户。不要自行安装依赖、提权、修改 PATH 或更改 PowerShell 执行策略。企业网络请参阅[代理与证书](docs/platforms.md#代理与证书)。

按用户指定的助手选择参数，未指定时使用当前助手。下文以 WorkBuddy 为例，预览和安装时应使用相同参数指定助手。

| 目标 | 参数 |
|---|---|
| WorkBuddy | `--agent workbuddy` |
| Codex | `--agent codex` |
| 用户明确指定两者 | `--agent "workbuddy,codex"` |
| 只安装 CLI | 用 `--cli-only` 替换整个 `--agent workbuddy`。已有 Skill 仍随程序更新。 |

当前助手不在表中时，先询问用户是否只安装 CLI。

### 预览

**Windows · PowerShell 或 CMD**

```powershell
npx.cmd -y --strict-ssl=true --ignore-scripts https://github.com/lxqy1234/laicai-cli/releases/download/v2.1.2/laicai-install.tgz --dry-run --agent workbuddy
```

**macOS · Bash 或 Zsh**

```sh
npx -y --strict-ssl=true --ignore-scripts https://github.com/lxqy1234/laicai-cli/releases/download/v2.1.2/laicai-install.tgz --dry-run --agent workbuddy
```

预览会下载并验证文件，不会安装或登录。核对版本、路径和目标助手。即使退出码为 0，也要查看是否有以下提示：

- **旧版 Skill**：迁移会将原目录整体移至[备份目录](docs/platforms.md#安装入口和目录)，不导入旧凭据。向用户说明备份位置，确认后才在安装命令末尾加 `--migrate`。
- **未完成的安装**或 `RECOVERY_REQUIRED`：转到[中断恢复](#中断恢复)。
- **文件冲突、权限、网络或验签错误**：停止并说明原因。保留用户修改，不绕过证书或签名检查。反馈错误时隐去凭据、环境变量和临时下载地址。

### 安装

确认预览无冲突后，去掉 `--dry-run`，保留已核对的助手参数。

**Windows · PowerShell 或 CMD**

```powershell
npx.cmd -y --strict-ssl=true --ignore-scripts https://github.com/lxqy1234/laicai-cli/releases/download/v2.1.2/laicai-install.tgz --agent workbuddy
```

**macOS · Bash 或 Zsh**

```sh
npx -y --strict-ssl=true --ignore-scripts https://github.com/lxqy1234/laicai-cli/releases/download/v2.1.2/laicai-install.tgz --agent workbuddy
```

## 3. 离线自检

**Windows · PowerShell**

```powershell
& "$env:LOCALAPPDATA\Laicai\bin\laicai-cli.exe" doctor
& "$env:LOCALAPPDATA\Laicai\bin\laicai-cli.exe" skills list --agent workbuddy
```

**Windows · CMD**

```bat
"%LOCALAPPDATA%\Laicai\bin\laicai-cli.exe" doctor
"%LOCALAPPDATA%\Laicai\bin\laicai-cli.exe" skills list --agent workbuddy
```

**macOS · Bash 或 Zsh**

```sh
"$HOME/.local/bin/laicai-cli" doctor
"$HOME/.local/bin/laicai-cli" skills list --agent workbuddy
```

本页安装包的 `doctor` 结果应符合下表。若 `pathStatus` 不是 `current`，继续使用完整路径。

| 字段 | 预期值 |
|---|---|
| `cliVersion`、`skillsVersion` | `2.1.2` |
| `protocolVersion` | `1.4.0` |
| `ok`、`releaseConfigured`、`signerConfigured` | `true` |

接入 Codex 时，第二条命令使用 `--agent codex`。多个助手分别检查，仅安装 CLI 时跳过第二条。目标的 `targets[].existing` 应包含 `laicai-shared` 和 `laicai-operations`。

向用户报告版本、接入的助手、备份位置和自检结果。目录检查不能确认 Skill 是否已加载。请新建会话，试问：“用来菜 CLI 的离线示例比较两家店的实收。”

## 中断恢复

仅在预览提示有未完成的安装且用户同意恢复时执行。包地址后只加 `--recover`。

**Windows · PowerShell 或 CMD**

```powershell
npx.cmd -y --strict-ssl=true --ignore-scripts https://github.com/lxqy1234/laicai-cli/releases/download/v2.1.2/laicai-install.tgz --recover
```

**macOS · Bash 或 Zsh**

```sh
npx -y --strict-ssl=true --ignore-scripts https://github.com/lxqy1234/laicai-cli/releases/download/v2.1.2/laicai-install.tgz --recover
```

此命令只恢复上次操作。完成后重新[预览](#预览)；若仍失败，保留原目录和备份。

## 登录

仅在用户要求时，用 `laicai-cli auth status` 查看本机记录。已有有效授权时无需重复配对。首次登录、授权失效或待激活时，请本人在本机终端运行：

```sh
laicai-cli auth login
```

请本人在同一台电脑的浏览器中核对飞书账号、门店范围、有效期和配对号。不是本人发起或配对号不一致时取消。新授权激活后会替换同一账号的原授权，包括其他设备上的授权。

登录凭据保存在 Windows 凭据管理器或 macOS 钥匙串。Agent 助手不代为确认，不接收配对链接、配对号或凭据。暂不支持设备码登录；无法使用本机浏览器时，请使用经营 BI 网页。参阅[登录与退出](docs/platforms.md#登录与退出)。
