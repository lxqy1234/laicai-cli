---
name: laicai-operations
description: 查询来菜经营概览，解释门店应收、实收、目标达成率、桌均与人效口径。
---

# 经营概览

查询真实经营概览时，先确认日期和门店范围，再串行执行：

1. `laicai-cli schema realtime` 核对本人权限、允许参数、门店 UUID 和字段字典。本次会话已核对则复用。无法确定门店时先问清，越权整单停止，不删掉门店继续查。
2. 例如查询 2026 年 11 月：`laicai-cli operations +overview --month 2026-11`。按用户问题替换月份；日期区间改用 `--start` 和 `--end`。指定门店时用 `--store-ids` 一次传入已核实的 UUID，不能逐店循环或再执行同义命令 `query realtime`。

说明日期、查询及有日报的门店数、金额与单位。先看 `truncated`、`rowCount` 和日报天数，单列缺报；无记录或空值不计作零。截断时先收窄范围，不把部分结果当作完整汇总。汇总或跨店比较先阅读[经营口径](references/metrics.md)。

授权异常按 laicai-shared 提示用户本人操作，不索取凭据。风控、红线登记等未接入业务仍用原 BI。只有用户明确要求演示时，才用 `laicai-cli operations +overview --demo` 并标明“离线示例，非真实经营数据”。不以演示替代失败的查询。
