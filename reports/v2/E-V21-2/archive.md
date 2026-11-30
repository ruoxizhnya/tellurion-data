# E-V21-2 · 归档不丢身份（`I-V21.P6`）

- 证据号：`E-V21-2`（与 D-07 的两态一致性抽检同属该证据目录；本文件只记 D-05 的归档腿）
- 任务：D-05 `DATA-V2-W1-LAKE-LIFECYCLE`（`I-V21.P6`）
- 取证日：2026-12-01
- 代码：`internal/lake/lifecycle.go`（`Archive` / `LookupByHash` / `verifyArchive`）、`internal/lake/lifecycle_test.go`

## 1. 判据与实跑

```
go test ./internal/lake -run TestArchiveIdentity -v -count=1
```

| 断言 | 结果 |
|---|---|
| 归档后按原 hash 解析，走归档副本（`archived=true`）、manifest 的 hash 与行数不变、行逐行逐字节一致 | PASS |
| 未归档的活动分区按 hash 解析走原分区（`archived=false`）、分区坐标不变 | PASS |
| 人为截断归档目录里的数据文件 → `LookupByHash` 返回 `ErrArchiveCorrupt`（不返回数据） | PASS |
| 同一分区未被损坏的另一份归档副本仍可解析（隔离，不误伤） | PASS |
| 归档副本损坏后原分区仍可直接读出同一内容（灾备恢复通道完好） | PASS |
| 重复归档走幂等路径时也把腐坏暴露成 `ErrArchiveCorrupt`，不吞成 `already_archived` | PASS |
| 不存在的 hash → `ErrHashNotFound`；形状不合法的 hash → `ErrInvalidContentHash` | PASS |

实测（真实夹具 20,000 行，分区 `market.ohlcv_daily_qfq/2026-09-24_2026-09-30`）：

- 归档副本目录：`_archive/market.ohlcv_daily_qfq/2026-09-24_2026-09-30`
- 两份快照：`8dfb95dc7f28425605fa143f732e9728e953f7a36b17b780c6a6934be7881e00`（10,003 行）、
  `0b784200d1a579bd774eb9c6c396e4c7810b45908bac77ce883365b1526c1572`（9,997 行）
- 归档索引 `_archive/index.json` 逐 hash 登记「归档目录 + 分区 + 行数」，marker `archived.json`
  写在原分区目录里，保留全部 content hash。

## 2. 语义（为什么这么选）

- **原分区不删**：`Archive` 的写入只有「新归档目录 + 索引 + 原分区里的 `archived.json`」，
  不删也不改任何既有文件。所以「归档失败保留原分区」在实现上是默认成立的，
  破坏验证只需证明这条不变量是承重的（见 `mutation.log` 第 2 轮）。
- **归档后走副本、不走原分区**：分区带 `archived.json` 时 `LookupByHash` 从归档副本解析。
  副本损坏返回 `ErrArchiveCorrupt` 并**不静默退回原分区**——原分区留着是为了灾备恢复，
  不是为了把归档腐坏藏起来；若静默回退，归档介质坏了也永远发现不了。
- **索引与标记的写序**：先索引后标记。反过来的话，一旦写到一半，就会出现
  「分区自称已归档、但按 hash 查索引查不到」的悬挂态。

## 3. 破坏验证

见 `reports/v2/E-V21-2/mutation.log` 第 2 轮：把「归档副本损坏即报错」改成「静默退回原分区」，
`TestArchiveIdentity` 红（`归档副本损坏时没有返回 ErrArchiveCorrupt: <nil>`），逐字节还原后复绿。

## 4. 未覆盖（如实登记）

- 归档**介质迁移**（本地 → 对象存储/冷存）与跨机校验不在本单，归后续有存储凭据的单。
- 归档后的保留回收不提供代码入口（`Plan` 只出清单），见 `E-V04-4/lifecycle.md` §2。
