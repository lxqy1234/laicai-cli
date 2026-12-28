# 核对下载文件

安装请使用 [npx 安装指南](../INSTALL.md)。以下步骤仅供审查发布产物，不是另一种安装方法。只核对 `github.com/lxqy1234/laicai-cli` 的正式发布页或指定候选标签。请从已信任的版本或管理员处核对下方公钥。仅从同一下载位置同时取公钥和文件，不能证明它们没被一起替换。

```text
-----BEGIN PUBLIC KEY-----
MCowBQYDK2VwAyEA7kSh5M0s3XPsG8ZiSCATmXp0KtIuuocMsvvVJuOna/U=
-----END PUBLIC KEY-----
```

## 独立核验发布文件

[正式版 2.1.0](https://github.com/lxqy1234/laicai-cli/releases/tag/v2.1.0) 只有四个发布附件：`laicai-install.tgz`、`manifest.json`、`manifest.sig` 和 `laicai-cli-darwin-arm64`。签名清单的发布序号为 **3**，仅含 `darwin-arm64`。GitHub 自动生成的源码压缩包不是安装包。下表中的 Windows 和 Linux 文件名仅供后续验收参考。

| 平台 | 清单和分离签名 | 程序 |
|---|---|---|
| Apple 芯片 Mac | `manifest.json`、`manifest.sig` | `laicai-cli-darwin-arm64` |
| Windows x64 | `manifest.json`、`manifest.sig` | `laicai-cli-windows-amd64.exe` |
| Linux x64 | `manifest-linux.json`、`manifest-linux.sig` | `laicai-cli-linux-amd64` |

旧版 2.0.x 更新器会拒绝包含未知平台的整份清单，因此将来提供 Linux 时需单独签名。不同清单应指向同一个源码提交、发布序号和引导包。缺少本平台的签名、清单或程序时，不能改用另一个平台的文件。

从同一标签下载对应清单、签名和待核对的文件。把上面的完整公钥保存为 `release.pem`。使用支持 Ed25519 的 OpenSSL 3 或更高版本，在新的下载目录中执行以下示例。若核验 Linux，命令中的 `manifest.sig` 和 `manifest.json` 需同时换成 `manifest-linux.sig` 和 `manifest-linux.json`。

```sh
{ tr -d '\r\n' < manifest.sig | tr '_-' '/+'; printf '=='; } | openssl base64 -d -A > signature.bin
openssl pkeyutl -verify -pubin -inkey release.pem -rawin -in manifest.json -sigfile signature.bin
```

签名不通过就停止。通过后，核对仓库名、版本、有效期、协议、发布序号和目标系统，确认清单未过期且版本未被撤回。2.1.0 使用协议 `1.4.0`；清单 `commit` 是[源码提交](https://github.com/lxqy1234/laicai-cli/commit/d10389c09467e2832c8c3cf1a385b3fb64125e1c5bf9e85e2b42d550d655090c)的前 40 位，`notes` 末尾是完整的 64 位提交 ID。两者都要与标签指向的提交相符。

在 Apple 芯片 Mac 上核对程序和引导包：

```sh
wc -c < laicai-cli-darwin-arm64
shasum -a 256 laicai-cli-darwin-arm64
wc -c < laicai-install.tgz
shasum -a 256 laicai-install.tgz
```

分别与 `artifacts` 中 `platform=darwin-arm64` 的 `program.size`（字节）及 `program.sha256` 对照。引导包 `laicai-install.tgz` 对应 `bootstrap`。不一致就不要执行。没有验签工具、系统阻止执行或不确定版本时，请联系管理员；不要关闭系统的安全检查。

## 自动校验和信任边界

- npx 首次获取的脚本依赖指定仓库、固定标签与 HTTPS。引导包只包含 `package.json`、`install.cjs` 和公开验签密钥 `release.pub`，没有安装阶段脚本。它负责验证清单签名和下载的 Go 程序，不能靠脚本自己证明脚本可信。需要独立核验时，可按上文核对同一标签的引导包。
- Go 更新器只从本仓库的最新正式 Release 读取清单与分离签名。校验通过后，按已签版本和本机平台获取程序；不会把个人授权、网关 Key、Cookie 或来源页地址传到文件存储。
- 只有签名清单带有更高发布序号、明确标记回退、停用当前问题版本且目标版本未停用时，更新器才能降级。文件回退不回滚授权。
- CLI 和 Skill 是一起验收的；程序版本、Skill 版本与业务协议分别记录。发布清单签名和系统开发者签名是两件事，前者不替代后者。
