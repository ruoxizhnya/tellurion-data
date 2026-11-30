# E-V21-3 · 快照回退与冻结（D-08，`I-V21.P5`）

- 任务：`DATA-V2-W1-SNAPSHOT-FALLBACK` ＝ `I-V21.P5`（派单 `tellurion:reports/v2-0-w1-dispatch-prep-2026-12-01.md` §7 D-08）
- 代码：`internal/serving/{cache.go,dataset.go,cache_test.go}`
- 登记：仍是 `reports/v2/COVERAGE.d/d-03-dataset-identity.md` 的 `E-V21-3`（不新建登记文件，避免 R-F 跨文件重复）
- 同目录：`report.md`（D-06 转正腿）、`mutation.log`（第 3 轮 = 本条）

## 1. 判据与实跑

```text
go test ./internal/serving -run TestSnapshotFallback -v -count=1
--- PASS: TestSnapshotFallback (0.00s)
    --- PASS: TestSnapshotFallback/当前快照坏_⇒_服务上一快照并标记_fallback_+_告警
    --- PASS: TestSnapshotFallback/两个都坏_⇒_冻结：零值_Dataset，错误里能看出请求与候选
    --- PASS: TestSnapshotFallback/跨_adjustment_basis_不回退（反例）
    --- PASS: TestSnapshotFallback/索引只留最近_N_个：更早的不可用即冻结
    --- PASS: TestSnapshotFallback/未知_hash_不回退：那是「没这个快照」，不是「快照坏了」
```

| 判据 | 断言 |
|---|---|
| 当前快照读失败 → 上一快照 | 注入内容指纹漂移后 `Get(新 hash)` **不报错**，返回上一快照：`Fallback=true`、`FallbackFrom=新 hash`、`Hash=旧 hash`，内容是上一份（收盘价 10 而不是 11）；同时发 1 条 `FallbackEvent{RequestedHash, ServedHash, Frozen=false, Reason}` |
| 回退也失败 → 冻结 | 两个都坏 ⇒ `ErrSnapshotFrozen`，返回**零值 `Dataset`**（`require.Equal(t, Dataset{}, ds)`）——不是「空但 200」的形态；错误文本同时含请求 hash 与试过的候选；告警 `Frozen=true`、`ServedHash` 为空 |
| 跨口径不回退（反例） | 坏掉的 `hfq` 快照在缓存里只有同窗口的 `qfq` 邻居 ⇒ 冻结，**不**拿 qfq 顶替；错误含「均不可用」 |
| 最近 N 个可用 | `PreviousSnapshots=2` 时口径索引只留 2 个：v3 坏 → 回退 v2；v2 也坏 → 冻结（v1 已不在索引里，不往前捞） |
| 未知 hash | `ErrSnapshotNotFound`，不回退、不告警（「没这个快照」≠「快照坏了」） |

## 2. 实现要点与边界

- 上一快照索引按**口径键**组织：`universe_hash | window_start | window_end | frequency | adjustment_basis`
  （剔除 `data_version` —— 回退到上一快照正是换了 data_version）；键在 `Store` 落定时记进条目，
  回退不受条目内容后来被篡改的影响。
- 只有 `ErrSnapshotMismatch` 类失败才回退；`ErrSnapshotNotFound` 与其它错误原样上抛。
- 冻结是**错误**（`ErrSnapshotFrozen`，定义在 `cache.go`），不是 `Dataset` 的一种状态：
  `errors.go` 现有错误码文本未改，「不预置无产出方字段」的口径继续成立。
- 回退条目本身不修复、不驱逐：每次取数都会重新自证，坏条目不会被服务。
- `Dataset` 新增 `fallback` / `fallback_from` 两个 JSON 键（`omitempty` 只作用于后者的空值）。
- 未接线：`httpapi` 的 `sentinelCodes` 尚未登记 `ErrSnapshotFrozen`（该文件不在本单边界内），
  当前按「未知错误 ⇒ 500 + 错误体」分诊，仍满足「不返回空集、不返回 200 空 body」。

## 3. 破坏验证

见 `mutation.log` 第 3 轮：把口径键里的 `adjustment_basis` 去掉（允许跨口径回退），
`TestSnapshotFallback/跨_adjustment_basis_不回退（反例）` 变红（`Expected error ... but got nil`），
逐字节还原（SHA256 `E669E0E4…96FEB661` 前后一致）后复绿。

## 4. 未覆盖（不得写成通过）

| 项 | 状态 | 归属 / 重开条件 |
|---|---|---|
| `ErrSnapshotFrozen` 的 HTTP 状态码与错误码登记 | 未接线 | `internal/httpapi/server.go` 的 `sentinelCodes`（不在 D-08 边界内）；当前落 500 + 错误体 |
| 快照回退的真实故障注入（磁盘/库层） | 未跑 | 本单用缓存条目篡改复现「自证失败」；真实 IO 故障需 W1-02 容器或有表 owner 的单 |
| 回退事件落库 / 告警通道 | 未做 | 装配层（`CacheOptions.Alert` 已留回调） |
