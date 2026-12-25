---
name: laicai-shared
description: 核对来菜 CLI 的本机状态、版本、授权和 Skill 识别情况，排查无法查数的原因。
---

# 来菜 CLI 诊断

查数前先用 `laicai-cli schema` 核对本人的数据集、门店范围和允许参数。只问经营概览时用 `laicai-cli schema realtime` 即可，不重复读取目录。试点版只查询经营概览，其他数据到经营 BI 查看。

命令找不到时，核对安装位置和本会话 PATH。用 `laicai-cli doctor --format table` 检查版本、PATH 和宿主目录；落盘不代表已加载。`laicai-cli auth status` 只读本机记录，不代表服务端仍认可授权。

未登录或个人凭证到期时，请用户在本机运行 `laicai-cli auth login`，核对账号和配对号后由本人确认。新授权激活会替换同账号原授权。不得代为确认、读取旧凭据、索取密钥或手拼认证头。

程序、协议和 Skill 版本分别判断。被要求升级时停止查数，提示 `laicai-cli update --check`，由用户决定更新。限流时按提示等待，权限不足时停止；不要反复登录或改写 Skill。仅用户明确要求演示时用 `laicai-cli schema --demo`，标明虚构样例与本人权限无关。
