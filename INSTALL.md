# 来菜 CLI 安装指南

将[安装请求](README.md#让-agent-助手安装)发给 Agent 助手，由助手在本机按以下步骤操作。

用户只要求安装时，完成离线自检即可。登录由本人确认，查询经营数据需由用户另行提出。

## 1. 检查现有安装

2.1.0 仅支持 Apple 芯片 Mac。请在用户的桌面会话中操作。其他平台请使用经营 BI 网页。

如果 `~/.local/bin/laicai-cli` 已存在，先检查版本和安装状态：

```sh
~/.local/bin/laicai-cli --version
~/.local/bin/laicai-cli doctor
```

- **已安装所需版本和 Skill**：直接进行[离线自检](#3-离线自检)。
- **升级**：运行 `~/.local/bin/laicai-cli update --check`。核对当前版本和目标版本，经用户确认后执行 `~/.local/bin/laicai-cli update --yes`，再自检。升级只更新程序和已接入的 Skill，无需重新登录。
- **首次安装、添加助手或遇到 `RECOVERY_REQUIRED`**：继续第 2 步。已有更高版本时不要用旧包覆盖。

## 2. 预览与安装

```sh
node -p "process.platform + '-' + process.arch + ' ' + process.version"
npx --version
```

需要原生 `darwin-arm64` 和 Node.js 18.17+。显示 `darwin-x64` 时请检查终端和 Node.js 是否在原生模式下运行。缺少运行环境时先告知用户，不自行安装依赖、提权或修改 PATH。企业网络请参阅[代理与证书](docs/platforms.md#代理与证书)。

按用户指定的助手选择参数，未指定时使用当前助手。下文以 WorkBuddy 为例，预览和安装时应使用相同参数指定助手。

| 目标 | 参数 |
|---|---|
| WorkBuddy | `--agent workbuddy` |
| Codex | `--agent codex` |
| 用户明确指定两者 | `--agent workbuddy,codex` |
| 只安装 CLI | 用 `--cli-only` 替换整个 `--agent workbuddy`。已有 Skill 仍随程序更新。 |

当前助手不在表中时，先询问用户是否只安装 CLI。

### 预览

```sh
npx -y --strict-ssl=true --ignore-scripts https://github.com/lxqy1234/laicai-cli/releases/download/v2.1.0/laicai-install.tgz --dry-run --agent workbuddy
```

预览会下载并验证文件，不会安装或登录。核对版本、路径和目标助手。即使退出码为 0，也要查看是否有以下提示：

- **旧版 Skill**：迁移会将原目录整体移至 `~/.laicai/backups/`，不导入旧凭据。向用户说明备份位置，确认后才在安装命令末尾加 `--migrate`。
- **未完成的安装**或 `RECOVERY_REQUIRED`：转到[中断恢复](#中断恢复)。
- **文件冲突、权限、网络或验签错误**：停止并说明原因。保留用户修改，不绕过证书或签名检查。反馈错误时隐去凭据、环境变量和临时下载地址。

### 安装

确认预览无冲突后，去掉 `--dry-run` 执行安装：

```sh
npx -y --strict-ssl=true --ignore-scripts https://github.com/lxqy1234/laicai-cli/releases/download/v2.1.0/laicai-install.tgz --agent workbuddy
```

## 3. 离线自检

```sh
~/.local/bin/laicai-cli doctor
~/.local/bin/laicai-cli skills list --agent workbuddy
```

本页安装包的 `doctor` 结果应符合下表。若 `pathStatus` 不是 `current`，继续使用完整路径。

| 字段 | 预期值 |
|---|---|
| `cliVersion`、`skillsVersion` | `2.1.0` |
| `protocolVersion` | `1.4.0` |
| `ok`、`releaseConfigured`、`signerConfigured` | `true` |

接入 Codex 时，第二条命令使用 `--agent codex`。多个助手分别检查，仅安装 CLI 时跳过第二条。目标的 `targets[].existing` 应包含 `laicai-shared` 和 `laicai-operations`。

向用户报告版本、接入的助手、备份位置和自检结果。目录检查不能确认 Skill 是否已加载。请新建会话，试问：“用来菜 CLI 的离线示例比较两家店的实收。”

## 中断恢复

仅在预览提示有未完成的安装且用户同意恢复时执行。包地址后只加 `--recover`：

```sh
npx -y --strict-ssl=true --ignore-scripts https://github.com/lxqy1234/laicai-cli/releases/download/v2.1.0/laicai-install.tgz --recover
```

此命令只恢复上次操作。完成后重新[预览](#预览)；若仍失败，保留原目录和备份。

## 登录

仅在用户要求时，用 `~/.local/bin/laicai-cli auth status` 查看本机记录。已有有效授权时无需重复配对。首次登录、授权失效或待激活时，请本人在本机终端运行：

```sh
~/.local/bin/laicai-cli auth login
```

请本人在浏览器核对飞书账号、门店范围、有效期和配对号。不是本人发起或配对号不一致时取消。新授权激活后会替换同一账号的原授权，包括其他设备上的授权。

Agent 助手不代为确认，不接收配对链接、配对号或凭据。无法使用本机浏览器时，请使用经营 BI 网页。参阅[登录与退出](docs/platforms.md#登录与退出)。
