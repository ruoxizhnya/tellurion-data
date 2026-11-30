# E-V21-3 · 转正路径有账可查、失败可回滚（D-06 交付）

- 任务：`DATA-V2-W1-PROMOTION-PATH`（`I-V21.P3`）
- 判据来源：设计 §3 `E-V21-3`（`go test ./internal/serving -run TestPromotionPath -v`，失败模式「回退失败」）
- 代码：`internal/serving/dataset.go`（转正段）＋ `internal/serving/promotion_test.go`
- 前置：D-03 的 `DatasetIdentity`（提交 `4a06981`，已 push 至 `e964ddb`）
- 边界：只改 `internal/serving/dataset.go` 与其测试；`export.go` / `cache.go` / `ports.go` / `internal/lake` / `internal/store` 未动
- 登记：`reports/v2/COVERAGE.d/d-03-dataset-identity.md`（`[T]`，与 D-03 同一文件）

## 1. 形状（D-08 的扩展点已写进注释）

```go
type PromotionRequest struct { Source DatasetIdentity; Target lake.Partition; Direction PromotionDirection; Operator string }
type PromotionRecord struct {  // 源 hash / 目标分区 / 时间 / 操作者 / 结果 / 回滚标记 / 原因
    SourceHash, SourceContentHash, TargetHash, PreviousHash string
    Target lake.Partition; Direction PromotionDirection; Operator string
    StartedAt, FinishedAt time.Time; Result PromotionResult; RolledBack bool; Error string
}
type PromotionSink interface { Current / Write / Restore }   // 目标端端口（本包不落盘、不碰 store 写面）
type PromotionLedger interface { Append / Records }          // 成功与失败都记账
type Promoter / NewPromoter(PromoterOptions{Sink, Ledger, Now, Alert})
```

三条硬口径：

1. **方向单向**：`Promote` 只接受 `research_to_production`；`production_to_research` 与未声明方向都返回
   `ErrPromotionDirection`，且**不碰目标端**（零写、零回滚、零账目）。
2. **身份前置**：源缺 `dataset_snapshot_hash` ⇒ `ErrIdentityMissing`；缺湖侧内容地址 ⇒
   `ErrIdentityIncomparable`（无法证明源与目标同内容）；目标分区越出身份窗口 ⇒ `ErrIdentityMismatch`。
3. **失败回滚**：写失败或目标读回 ≠ 源 ⇒ 目标分区回滚到 `PreviousHash`（空串 = 分区此前不存在 ⇒ 删除本次写入）；
   回滚失败时账上同时留两条原因（`"... ; rollback failed: ..."`）并置 `RolledBack=false`，不谎称已回滚。
   **没写就失败**（如读目标分区失败）不回滚——那时 `PreviousHash` 不可知，回滚等于用猜的状态覆盖目标。

`Dataset` 形状定稿说明写在类型注释里：本条不预置 `fallback` / `frozen` / `Dataset.Identity` 等空字段
（没有产出方的字段会被下游当成「已实现」），这些由 D-08 与 `cacheEntry` 一起加。

## 2. 判据实跑

```text
go test ./internal/serving -run TestPromotionPath -v -count=1
    promotion_test.go:136: E-V21-3 转正：source=82c9ebecbf9040a5efec8bac0b78e87c2dc36119ed0cb068b3be20b8418f32a8
      target=market.ohlcv_daily_qfq/2026-10-22..2026-10-23
      readback=a07015fa861b149bf147efded67957a81b6edf869ac1e5340ca9ba2bac4315b0 result=succeeded
--- PASS: TestPromotionPath (0.00s)
    --- PASS: .../转正成功：账目含源_hash_与目标分区，源与目标读回同_hash
    --- PASS: .../目标写失败：回滚到转正前并告警
    --- PASS: .../目标读回与源不一致：阻断并回滚
    --- PASS: .../回滚也失败：账目同时留两条原因且不谎称已回滚
    --- PASS: .../读目标分区失败：记账但不写不滚
    --- PASS: .../前置不成立一律不碰目标端（反向方向 / 方向未声明 / 缺操作者 / 目标坐标非法 / 源缺身份 / 源未登记湖侧内容 / 目标越出身份窗口）
    --- PASS: .../Sink_缺失即拒绝构造
ok  	tellurion-data/internal/serving	0.068s
```

- 「源 hash 与目标读回 hash 相等」：`record.TargetHash == record.SourceContentHash`（同为湖侧内容口径）；
  六分量身份 `SourceHash` 进账，可回溯到具体快照。
- 「失败回滚」：注入写失败后 `sink` 的分区内容回到 `previous-content-hash`，账目 `failed` + `RolledBack=true` + 告警 1 次。
- 目标端是**端口**：本包不落盘、不写 `internal/store`；真 PG 目标与湖写接口归 D-04 / 宽表侧。

## 3. 破坏验证

见同目录 `mutation.log`：两轮（读回比较方向反转、回滚分支短路），四要素齐全，
逐字节还原后 SHA256 均为 `747138A5…56D8F7`。

## 4. 未覆盖（不得写成通过）

| 项 | 状态 | 归属 / 重开条件 |
|---|---|---|
| 真实目标端（PG 宽表 / 湖写接口）的转正 | 未做：`PromotionSink` 目前只有测试替身；Parquet 导出与 lake 写归 D-04，宽表写归 D-04/D-22 | D-04 落地 `PromotionSink` 的湖实现后，用真根目录跑一次 `TestPromotionPath`（读写回滚都走真文件） |
| 账本落库 | 未做：仓内还没有转正表的 owner；`PromotionLedger` 是可替换端口，默认进程内 | 有表 owner 时实现落库版 `PromotionLedger` 并补 PG 腿 |
| `I-V21.P5` 快照回退（同 `E-V21-3`） | 未做 | D-08（`cache.go` + `dataset.go`），届时把 `fallback.md` 补进本目录、在同一登记文件追加说明（R-F：同一条 E-ID 只许一个登记文件） |
