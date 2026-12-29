# 来菜 CLI

面向门店经营团队和 Agent 助手的命令行工具，可查询授权门店的实收、目标达成率、桌均、人效和日报覆盖情况。

[安装](#安装) · [查询经营概览](#查询经营概览) · [更新](#更新) · [常见问题](docs/platforms.md) · [发布说明](https://github.com/lxqy1234/laicai-cli/releases/latest)

## 安装

[2.1.2](https://github.com/lxqy1234/laicai-cli/releases/tag/v2.1.2) 支持 **Windows x64** 和 **Apple 芯片 Mac**。首次安装需要与系统架构匹配的 Node.js 18.17+ 和 npx。其他平台请使用经营 BI 网页。

### 让 Agent 助手安装

将以下内容发给能在本机执行命令的 Agent 助手：

```text
请按安装指南在本机安装来菜 CLI，接入当前助手并完成离线自检。
迁移旧版前请先问我。不要代我登录或查询经营数据。
https://github.com/lxqy1234/laicai-cli/blob/main/INSTALL.md
```

### 在终端安装

**Windows x64 · PowerShell 或 CMD**

```powershell
npx.cmd -y --strict-ssl=true --ignore-scripts https://github.com/lxqy1234/laicai-cli/releases/download/v2.1.2/laicai-install.tgz
```

**Apple 芯片 Mac · Bash 或 Zsh**

```sh
npx -y --strict-ssl=true --ignore-scripts https://github.com/lxqy1234/laicai-cli/releases/download/v2.1.2/laicai-install.tgz
```

首次安装优先接入 WorkBuddy，其次是 Codex。两者都未检测到时只安装 CLI。要指定助手、迁移旧版或恢复中断的安装，请参阅[安装指南](INSTALL.md)。

安装后请新建 Agent 助手会话。日常查询和更新无需 Node.js。安装程序不修改 PATH。若找不到 `laicai-cli` 或版本不对，请用[对应终端的完整路径](docs/platforms.md#安装入口和目录)替换下文命令中的 `laicai-cli`。

## 查询经营概览

### 离线示例

无需登录。示例只包含两家虚构门店 2026 年 11 月的数据。

```sh
laicai-cli operations +overview --demo --month 2026-11 --format table
```

示例乙店没有有效月目标。表中的达成率显示为「—」，计算平均值时不计入该店。

### 登录

查询真实数据需要经营 BI 权限。首次查数前，请本人在本机终端运行：

```sh
laicai-cli auth login
```

在同一台电脑的浏览器中核对飞书账号、配对号、门店范围和有效期。配对号与终端不一致时请取消。新授权生效后，同一账号的原授权会失效，包括在其他设备或旧版上使用的授权。

登录凭据保存在 Windows 凭据管理器或 macOS 钥匙串。暂不支持设备码登录；无法使用本机浏览器时，请使用经营 BI 网页。

### 按日期查询

登录后可以问 Agent 助手：“昨天我负责的门店一共实收多少？有几家没报日报？”

也可以在终端查询。以下示例覆盖本人有权查看的全部门店，日期为 2026 年 11 月 1 日至 7 日：

```sh
laicai-cli operations +overview --start 2026-11-01 --end 2026-11-07 --format table
```

| 参数 | 说明 |
|---|---|
| `--start`、`--end` | 同时指定起止日期，含首尾，最长 366 天。 |
| `--month 2026-11` | 按自然月查询，不能与起止日期同用。 |
| `--store-ids` | 指定门店。用 `laicai-cli schema realtime` 查看可用的门店 ID，多个 ID 用英文逗号分隔。 |
| `--format table` | 以表格显示，默认输出 JSON。 |
| `--dry-run` | 只预览请求，不查数据或校验权限。不能与 `--demo` 同用。 |

`query realtime` 和 `operations +overview` 查询相同的数据。所选门店中如有未授权门店，整次查询都会被拒绝。

### 统计口径

经营概览只统计有日报的门店，缺报不按零营收处理。跨店实收按店相加，达成率、人效和桌均分别取各店有效值的算术平均。详见[经营指标](skills/laicai-operations/references/metrics.md)。

## 常用命令

| 命令 | 用途 |
|---|---|
| `laicai-cli doctor` | 离线检查程序、Skill 和命令路径 |
| `laicai-cli doctor --online` | 使用已有授权检查网关和数据目录 |
| `laicai-cli auth status` | 查看本机登录记录 |
| `laicai-cli whoami` | 联网核对本人身份和权限范围 |
| `laicai-cli schema` | 查看当前授权目录 |
| `laicai-cli skills list` | 查看内置 Skill 和本机目录 |
| `laicai-cli auth logout` | 撤销本次授权并清理本机凭据 |

配置 Agent 助手时会安装[共享诊断](skills/laicai-shared/SKILL.md)和[经营概览](skills/laicai-operations/SKILL.md)两份 Skill。菜品、顾客反馈、人力成本和稽核仅有口径说明，实际查询请使用经营 BI 网页。

## 更新

Mac 上的 2.0.0、2.1.0 和 2.1.1 可继续使用。Windows 和 Mac 使用相同的更新命令，无需登录。

```sh
laicai-cli update --check
laicai-cli update
```

`update --check` 只检查版本。`update` 在确认后更新程序和已接入的 Skill。更新后请新建 Agent 助手会话。

[验证发布文件](docs/verification.md) · [数据与隐私](docs/platforms.md#数据与隐私) · [查询错误](docs/platforms.md#查询错误)

## 开发

源码构建需要 Go 1.25+。普通构建不含正式配对验签公钥，仅用于离线验证。

```sh
go test -race ./...
go vet ./...
node --test bootstrap/install.test.cjs bootstrap/native.test.cjs
```

本仓库未附开源许可证。
