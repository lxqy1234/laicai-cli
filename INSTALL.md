# 让 Agent 助手安装来菜 CLI

把[这段安装请求](README.md#让-agent-助手安装)发给能在你电脑上执行命令的 Agent 助手。以下步骤供 Agent 助手执行。

**完成标准：** 在用户实际使用、正式版本已开放的设备上，程序可运行，指定接入的工具能找到两份 Skill，离线自检通过。用户只要安装时，到这里就停止。安装、登录和查询是三件事。

## 1. 先区分升级和初装

**正式版 2.1.0 只开放 Apple 芯片 Mac 的本机桌面。** 请在用户实际使用的电脑上操作。Windows、Linux、Intel Mac、SSH 和云端容器请先用经营 BI 网页。不要在另一台机器代装或复制授权，详见[平台说明](docs/platforms.md)。

**已有 2.0.0 或更高版本：** 若 `~/.local/bin/laicai-cli` 已存在，先用完整路径执行 `--version` 和 `doctor`。

- 升级：运行 `~/.local/bin/laicai-cli update --check`，核对当前版本和目标版本。用户同意后才运行 `~/.local/bin/laicai-cli update --yes`。不为升级而退出或重登，也不通过旧安装包降级。
- 更新只覆盖已接入的工具。目标版本和工具都已就绪时直接到第 3 步自检。需要补接工具，或者收到 `RECOVERY_REQUIRED` 提示时，先检查下面的引导环境，再到第 2 步预览。

**初装、补接工具或恢复中断：** 在本机终端检查引导环境：

```sh
node -p "process.platform + '-' + process.arch + ' ' + process.version"
npx --version
```

- 需要原生 `darwin-arm64`，Node.js **18.17 或以上**。若显示 `darwin-x64`，先确认终端和 Node 都是原生 ARM64 版本。企业 HTTPS 代理另有[版本及证书要求](docs/platforms.md#代理与证书)。
- 缺少 Node 或 npx 时，向用户说明缺少什么并停止；未经确认不要安装运行环境、使用管理员权限或修改全局 PATH。
- 仅接入用户指定的工具。未指定时优先接入当前工具。自动配置 Skill 目前支持 WorkBuddy 和 Codex。其他 Agent 助手请先询问用户是否只安装命令行程序，不要冒用其他工具的目录。

## 2. 预览，再安装

下面以 WorkBuddy 为例。**如果当前工具是 Codex，把两条命令末尾的 `workbuddy` 都换成 `codex`**。只有用户明确要同时接入两边，才使用 `workbuddy,codex`。全新安装只要命令行时，用 `--cli-only` 替代整个 `--agent workbuddy`。该参数不新增 Agent 助手；已有受管 Skill 仍会随程序更新。

```sh
npx -y --strict-ssl=true --ignore-scripts https://github.com/lxqy1234/laicai-cli/releases/download/v2.1.0/laicai-install.tgz --dry-run --agent workbuddy
```

核对版本、安装入口、目标工具和迁移提示。预览也会从 GitHub 下载并校验文件，但不会安装或登录。**即使退出码是 0，也要检查是否提示未完成的安装。** 用户已明确要求安装，且预览没有冲突或待恢复事务时执行：

```sh
npx -y --strict-ssl=true --ignore-scripts https://github.com/lxqy1234/laicai-cli/releases/download/v2.1.0/laicai-install.tgz --agent workbuddy
```

- **检测到旧 Skill：** 先说明会把原目录整体备份到 `~/.laicai/backups/` 并移出扫描目录。用户同意后，在上面的安装命令末尾追加 `--migrate`。不要手动删除目录、读取旧凭据或尝试旧版签发。
- **提示「发现未完成的安装」：** 先确认用户希望恢复。使用下面的独立命令，包地址后只保留 `--recover`，不要加 `--agent`、`--dry-run`、`--migrate` 或 `--yes`。它只处理上次事务，不会继续安装或发起登录。执行后重新预览；如果仍报错，保留原目录和备份，不要反复重试。
- **同名文件被修改、权限不足、验签失败、清单过期或网络错误：** 停止并说明原因。不要强制覆盖、关闭证书校验、改用镜像脚本或手装二进制文件。不要在对话里粘贴下载跳转链接、完整日志或环境变量。企业网络需分别核对 npm、Node.js 与系统信任链，见[代理与证书](docs/platforms.md#代理与证书)。

仅用于上面确认过的中断恢复：

```sh
npx -y --strict-ssl=true --ignore-scripts https://github.com/lxqy1234/laicai-cli/releases/download/v2.1.0/laicai-install.tgz --recover
```

## 3. 离线验收

```sh
~/.local/bin/laicai-cli --version
~/.local/bin/laicai-cli doctor
~/.local/bin/laicai-cli skills list --agent workbuddy
```

- 使用上面的固定安装命令时，`doctor` 的 `cliVersion` 和 `skillsVersion` 均应为 `2.1.0`，`protocolVersion` 为 `1.4.0`；`ok`、`releaseConfigured`、`signerConfigured` 均为 `true`。若 `pathStatus` 不是 `current`（命令不在 PATH 或指向其他版本），继续用完整路径，不改用户配置。
- 对 Codex 使用 `skills list --agent codex`；两边都装时分开检查。看目标工具的 **`targets[].existing`**，应包含 `laicai-shared` 和 `laicai-operations`。不要把内置清单当成已安装。仅命令行安装时跳过此项。
- 告知用户实际版本、接入的工具、备份情况和检查结果。提示新建会话，试问「请用来菜 2026 年 11 月的离线示例，比较两家店的实收，并标明是示例」。如果未在新会话实际验证，不要把目录检查说成 Agent 助手已经识别。

## 4. 仅在用户要求时登录

先用 `~/.local/bin/laicai-cli auth status` 核对本机状态。已有有效授权不重复配对。需要新登录、重验或恢复待激活授权时，请本人在本机终端执行：

```sh
~/.local/bin/laicai-cli auth login
```

请本人在浏览器核对飞书账号、授权范围、有效期和本机配对号，再决定是否确认。不是本人发起或配对号不一致就取消。新个人授权激活后，同一账号的原授权会失效，包括其他设备。**不让用户把密钥、凭据或配对链接发进对话，不代替本人确认。** 当前正式服务不提供设备码登录；浏览器不可用时，请使用经营 BI 网页。

`auth status` 只检查本机记录，`whoami` 联网核实身份，`schema realtime` 查看经营概览权限。未授权、无权限或服务不可用时如实说明，不自动改用示例作答。实际查询须由用户另行提出，详见[查数边界](README.md#查数边界)。
