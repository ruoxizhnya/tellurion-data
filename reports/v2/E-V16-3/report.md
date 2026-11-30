# E-V16-3 · PIT 三时间（D-18 `DATA-V2-W1-PIT-CONTRACT` / `I-V16.P4`）

- 施工日：2026-12-01
- 判据命令：`go test ./internal/normalize -run TestPITContract -v -count=1`
- 落点：`internal/normalize/pit.go` 的 `ResolveKnowledgeTimes`（W0 已提交的双时点语义与 `VisibleAsOf` 原样保留，本次只追加，不回改）

## 判据与结果

| 判据（派发单 D-18 验收） | 落点 | 结果 |
|---|---|---|
| 三时间齐备时按最早可见时刻判定 | 子用例 `three_times_pick_the_earliest_visible_instant` | PASS：announced 1/5、effective 2/1、revised 1/10 ⇒ `VisibleAt` = 1/5 且 `Basis = announced_at` |
| `revised_at < announced_at` → 报错 | 子用例 `revised_before_announced_is_refused` | PASS：`ErrPITTimeInvalid`，错误点名两个字段 |
| 非 UTC 输入被拒绝或规范化并留痕 | 子用例 `non-UTC_input_is_normalised_and_traced` | PASS：+08:00 输入归一到 UTC，瞬时不变，`Normalized` 记一条「字段: 原值 -> UTC」 |
| 缺 `effective_at` 时显式降级（不得静默用 `announced_at` 顶替） | 子用例 `missing_effective_at_degrades_explicitly` | PASS：`Degraded=true` + `Degradation` 非空 + `EffectiveKnown=false` |
| 时区统一 UTC、日历校验（交易日/是否未来） | 子用例 `future_knowledge_time_is_refused` / `effective_at_on_a_non-trading_day_is_refused` | PASS：任一时刻晚于 `as_of` 阻断；生效日非交易日阻断（日历注入，本包不读表不读钟） |
| 错误路径给字段级原因 | 全部拒绝用例 | PASS：错误串点名 `announced_at` / `effective_at` / `revised_at` |

## 两条需要说明的口径判断（派发单未写死，按 fail-closed 取舍）

1. **`effective_at < announced_at` 也阻断**（`effective_before_announced_is_refused`）。派发单只点名 `revised_at < announced_at`；但既然可见时刻取三时间「最早」，若允许生效日早于公告日，可见时刻会被推到公告之前，直接构成前视。ADR-049 D4 要求缺失/非法一律 fail-closed，故同族阻断，错误信息写明 "visibility must not move ahead of announcement"。
2. **交易日校验只作用于 `effective_at`**。公告与修订可能发生在非交易日（周末公告是常态），对它们做交易日校验会把真实数据判成错误；生效日落在非交易日则说明时区/日历换算有问题，正是本条要拦的形态。「是否未来」对三者一律生效。

## 判据命令与设计原文的差异

设计 §3 写的是 `go test ./internal/schema -run TestPITContract -v`，但 `I-V16.P4` 的实现落点是 `internal/normalize/pit.go`，且 `internal/schema/visible_at.go` 的 `GateClass` 三集合在派发单里是 **DO NOT CHANGE**。判据因此在 `internal/normalize` 执行；在 `./internal/schema` 下运行该 `-run` 只会「无测试可跑」并退出 0（空跑变绿），不具证明力。
