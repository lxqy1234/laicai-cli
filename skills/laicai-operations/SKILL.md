---
name: laicai-operations
description: 查询来菜门店经营概览，比较应收、实收、目标达成率、桌均和人效，核对日报覆盖与缺报。
---

# 经营概览

CLI 仅查询本人有权查看的经营概览（`realtime`）。其他业务请使用经营 BI 网页。登录或授权异常按 `laicai-shared` 处理。

## 查询范围

先确认日期和门店。需要核对门店 ID、参数或字段时，运行 `laicai-cli schema realtime`。店名无法对应到唯一 ID 时，请用户确认。

例如，查询本人全部授权门店在 2026 年 11 月的经营概览：

```sh
laicai-cli operations +overview --month 2026-11
```

- 将月份替换为用户指定的月份。自选日期用 `--start 2026-11-01 --end 2026-11-07` 替代 `--month 2026-11`，含首尾，最长 366 天。
- 指定门店时，用 `--store-ids` 传入已核对的 UUID。多个 UUID 用英文逗号连接，整体加双引号。仅查询本人全部授权门店时才省略此参数。
- 一次请求可查询多家门店。`query realtime` 与 `operations +overview` 等价，无需逐店或重复执行。

经营 BI 每次查询都校验权限。CLI 自动核对目录，不缓存经营结果。遇到 `CLI_POLICY_CHANGED` 时，核对最新目录和范围后再查。权限不足时停止整次查询，不删减门店重试。

## 结果解读

1. 查看 `truncated`。结果截断时请用户缩小范围，不据此判断缺报或汇总。
2. 根据 `filters`、`rowCount` 和各店 `days` 说明日期、查询店数、有日报的店数及缺报情况。缺失值不按零处理。
3. 跨店比较时参阅[经营指标](references/metrics.md)，使用 BI 返回的 `summary` 和 CLI 的 `summaryBasis`。实收按店相加。达成率、人效和桌均各取有效门店的算术平均。

## 示例与预览

仅在明确要求演示时运行 `laicai-cli operations +overview --demo --month 2026-11`，注明“离线示例，非真实经营数据”。真实查询失败时不使用示例代替。

`--dry-run` 只预览请求，不校验权限，不能与 `--demo` 同用。
