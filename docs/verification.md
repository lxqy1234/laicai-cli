# 核对下载文件

安装请使用 [npx 安装指南](../INSTALL.md)。以下步骤仅供审查发布产物，不是另一种安装方法。只核对 `github.com/lxqy1234/laicai-cli` 的正式发布页或指定候选标签。请从已信任的版本或管理员处核对下方公钥。仅从同一下载位置同时取公钥和文件，不能证明它们没被一起替换。

```text
-----BEGIN PUBLIC KEY-----
MCowBQYDK2VwAyEA7kSh5M0s3XPsG8ZiSCATmXp0KtIuuocMsvvVJuOna/U=
-----END PUBLIC KEY-----
```

## 独立核验发布文件

先确认[正式发布页](https://github.com/lxqy1234/laicai-cli/releases/latest)上有对应系统的文件。**2.0.0 只发布了 Apple 芯片 Mac 版。** 下表列出各平台验收通过后使用的文件名，不表示已经发布。

| 平台 | 清单和分离签名 | 程序 |
|---|---|---|
| Apple 芯片 Mac | `manifest.json`、`manifest.sig` | `laicai-cli-darwin-arm64` |
| Windows x64 | `manifest.json`、`manifest.sig` | `laicai-cli-windows-amd64.exe` |
| Linux x64 | `manifest-linux.json`、`manifest-linux.sig` | `laicai-cli-linux-amd64` |

2.0.x 更新器遇到不认识的平台会拒绝整份清单，因此 Linux 单独签名。两份清单属于同一个发布版本，应指向相同的源代码提交、发布序号和引导包。缺少本平台的签名、清单或程序时，不能改用另一个平台的文件。

从同一标签下载对应清单、签名和待核对的文件。把上面的完整公钥保存为 `release.pem`。使用支持 Ed25519 的 OpenSSL 3 或更高版本，在新的下载目录中执行以下示例。若核验 Linux，命令中的 `manifest.sig` 和 `manifest.json` 需同时换成 `manifest-linux.sig` 和 `manifest-linux.json`。

```sh
{ tr -d '\r\n' < manifest.sig | tr '_-' '/+'; printf '=='; } | openssl base64 -d -A > signature.bin
openssl pkeyutl -verify -pubin -inkey release.pem -rawin -in manifest.json -sigfile signature.bin
```

签名不通过就停止。通过后核对 `repository`、`version`、`expiresAt`、`protocol`、发布序号和目标系统，确认未过期且不是被撤回版本。Apple 芯片 Mac 可检查文件：

```sh
wc -c < laicai-cli-darwin-arm64
shasum -a 256 laicai-cli-darwin-arm64
```

分别与 `artifacts` 中 `platform=darwin-arm64` 的 `program.size`（字节）及 `program.sha256` 对照。引导包 `laicai-install.tgz` 对应 `bootstrap`。不一致就不要执行。没有验签工具、系统阻止执行或不确定版本时，请联系管理员；不要关闭系统的安全检查。

## 自动校验和信任边界

- npx 首次获取的脚本依赖指定仓库、固定标签与 HTTPS。引导包只包含 `package.json`、`install.cjs` 和公开验签密钥 `release.pub`，没有安装阶段脚本。它负责验证清单签名和下载的 Go 程序，不能靠脚本自己证明脚本可信。需要独立核验时，可按上文核对同一标签的引导包。
- Go 更新器只从本仓库的最新正式 Release 读取清单与分离签名。校验通过后，按已签版本和本机平台获取程序；不会把个人授权、网关 Key、Cookie 或来源页地址传到文件存储。
- 只有签名清单带有更高发布序号、明确标记回退、停用当前问题版本且目标版本未停用时，更新器才能降级。文件回退不回滚授权。
- CLI 和 Skill 是一起验收的；程序版本、Skill 版本与业务协议分别记录。发布清单签名和系统开发者签名是两件事，前者不替代后者。
