# 验证发布文件

[npx 安装](../INSTALL.md)时，引导程序会验证发布清单的签名，并核对下载的程序。首次下载引导包依赖 GitHub 和 HTTPS。如需在运行前独立核验引导包和程序，请按以下步骤操作。

## 下载文件

[v2.1.2](https://github.com/lxqy1234/laicai-cli/releases/tag/v2.1.2) 包含五个附件。将前三个文件和本机对应的程序下载到同一空目录。GitHub 自动生成的源码压缩包不用于安装。

| 文件 | 用途 |
|---|---|
| `manifest.json` | 发布清单，包含版本、平台、文件大小和 SHA-256 摘要 |
| `manifest.sig` | 清单的 Ed25519 签名 |
| `laicai-install.tgz` | npx 引导包 |
| `laicai-cli-darwin-arm64` | Apple 芯片 Mac 程序，内含 Skill |
| `laicai-cli-windows-amd64.exe` | Windows x64 程序，内含 Skill |

## 验证签名

请与已信任版本中的公钥比对，或向管理员确认。仅从同一来源下载公钥和附件，无法排除两者同时被替换的风险。

将以下内容以纯文本保存为 `release.pem`（UTF-8，无 BOM）：

```text
-----BEGIN PUBLIC KEY-----
MCowBQYDK2VwAyEA7kSh5M0s3XPsG8ZiSCATmXp0KtIuuocMsvvVJuOna/U=
-----END PUBLIC KEY-----
```

在下载目录中运行以下命令。验签使用 `manifest.json` 的原始字节，请勿另存或重新排版。

**macOS 和 Windows · Node.js 18.17+**

```sh
node -e "const read = require('node:fs').readFileSync; const sig = Buffer.from(read('manifest.sig', 'utf8'), 'base64url'); if (require('node:crypto').verify(null, read('manifest.json'), read('release.pem'), sig)) console.log('OK'); else process.exit(1)"
```

输出 `OK` 表示验签通过。也可在 macOS 上使用 OpenSSL 3 或更高版本：

```sh
{ tr -d '\r\n' < manifest.sig | tr '_-' '/+'; printf '=='; } | openssl base64 -d -A > signature.bin
openssl pkeyutl -verify -pubin -inkey release.pem -rawin -in manifest.json -sigfile signature.bin
```

验签失败请停止安装。通过后核对以下信息：

- 仓库为 `lxqy1234/laicai-cli`，程序和 Skill 版本均为 `2.1.2`，协议为 `1.4.0`，发布序号为 `5`。平台为 `darwin-arm64` 和 `windows-amd64`。
- `commit` 为 [v2.1.2 标签对应提交](https://github.com/lxqy1234/laicai-cli/tree/v2.1.2)的前 40 位，`notes` 末尾为完整的 64 位提交 ID。
- 清单未过期，版本未被撤回或停用。

## 核对大小和摘要

**macOS · Bash / Zsh**

```sh
wc -c < laicai-cli-darwin-arm64
shasum -a 256 laicai-cli-darwin-arm64
wc -c < laicai-install.tgz
shasum -a 256 laicai-install.tgz
```

**Windows · PowerShell**

```powershell
Get-Item .\laicai-cli-windows-amd64.exe, .\laicai-install.tgz | Select-Object Name, Length
Get-FileHash .\laicai-cli-windows-amd64.exe, .\laicai-install.tgz -Algorithm SHA256 | Format-List Path, Hash
```

将每个文件的字节数和 SHA-256 与已验签的清单比较。摘要的英文字母不区分大小写。

| 文件 | 清单字段 |
|---|---|
| Mac 程序 | `artifacts` 中 `darwin-arm64` 对应的 `program.size` 和 `program.sha256` |
| Windows 程序 | `artifacts` 中 `windows-amd64` 对应的 `program.size` 和 `program.sha256` |
| 引导包 | `bootstrap.size` 和 `bootstrap.sha256` |

任一项不符，请停止安装。2.1.2 使用独立的清单签名，不含 Windows Authenticode 签名、Apple 开发者签名或公证。若系统阻止运行，请联系管理员，保留系统安全设置。

## 更新与回退

`laicai-cli update` 从 [GitHub Releases](https://github.com/lxqy1234/laicai-cli/releases/latest) 获取最新正式版的清单和签名，按平台下载程序，不向 GitHub 发送经营 BI 凭据。

只有更高序号的签名清单明确要求回退、停用当前版本且未停用目标版本时，更新器才允许降级。版本回退不会恢复已撤销的授权。
