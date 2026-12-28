# 验证发布文件

[npx 安装](../INSTALL.md)时，引导程序会验证发布清单的签名，并核对下载的程序。首次下载引导包依赖 GitHub 和 HTTPS。如需在运行前独立核验引导包和程序，请按以下步骤操作。

## 下载文件

从 [v2.1.0](https://github.com/lxqy1234/laicai-cli/releases/tag/v2.1.0) 下载以下四个附件，放在同一空目录。GitHub 自动生成的源码压缩包不用于安装。

| 文件 | 用途 |
|---|---|
| `manifest.json` | 发布清单，包含版本、平台、文件大小和 SHA-256 摘要 |
| `manifest.sig` | 清单的 Ed25519 签名 |
| `laicai-install.tgz` | npx 引导包 |
| `laicai-cli-darwin-arm64` | Apple 芯片 Mac 程序，内含 Skill |

## 验证签名

请与已信任版本中的公钥比对，或向管理员确认。仅从同一来源下载公钥和附件，无法排除两者同时被替换的风险。

将以下内容保存为 `release.pem`：

```text
-----BEGIN PUBLIC KEY-----
MCowBQYDK2VwAyEA7kSh5M0s3XPsG8ZiSCATmXp0KtIuuocMsvvVJuOna/U=
-----END PUBLIC KEY-----
```

在下载目录中使用 OpenSSL 3 或更高版本验证原始清单。不要重新格式化 `manifest.json`。

```sh
{ tr -d '\r\n' < manifest.sig | tr '_-' '/+'; printf '=='; } | openssl base64 -d -A > signature.bin
openssl pkeyutl -verify -pubin -inkey release.pem -rawin -in manifest.json -sigfile signature.bin
```

验证成功后，核对以下信息：

- 仓库为 `lxqy1234/laicai-cli`，程序和 Skill 版本为 `2.1.0`，协议为 `1.4.0`，发布序号为 `3`，平台仅有 `darwin-arm64`。
- `commit` 为[源码提交](https://github.com/lxqy1234/laicai-cli/commit/d10389c09467e2832c8c3cf1a385b3fb64125e1c5bf9e85e2b42d550d655090c)的前 40 位，`notes` 末尾为完整的 64 位提交 ID。
- 清单未过期，版本未被撤回或停用。

## 核对大小和摘要

```sh
wc -c < laicai-cli-darwin-arm64
shasum -a 256 laicai-cli-darwin-arm64
wc -c < laicai-install.tgz
shasum -a 256 laicai-install.tgz
```

将每个文件的字节数和 SHA-256 与已验签的清单比较：

| 文件 | 清单字段 |
|---|---|
| 程序 | `artifacts` 中 `darwin-arm64` 对应的 `program.size` 和 `program.sha256` |
| 引导包 | `bootstrap.size` 和 `bootstrap.sha256` |

任一项不符，请停止安装。本版使用独立清单签名，**不含 Apple 开发者签名或公证**。若 macOS 阻止运行，请联系管理员。

## 更新与回退

`laicai-cli update` 从 [GitHub Releases](https://github.com/lxqy1234/laicai-cli/releases/latest) 获取最新正式版的清单和签名，按平台下载程序，不向 GitHub 发送经营 BI 凭据。

只有更高序号的签名清单明确要求回退、停用当前版本且未停用目标版本时，更新器才允许降级。版本回退不会恢复已撤销的授权。
