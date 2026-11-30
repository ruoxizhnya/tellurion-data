# D-03 · 数据集统一身份与两态同 hash

- 会话/任务：D-03 `DATA-V2-W1-DATASET-IDENTITY`（`I-V04.P4`）＋ `I-V21.P1`；
  D-06 `DATA-V2-W1-PROMOTION-PATH`（`I-V21.P3`，同一会话续做）；
  D-05 `DATA-V2-W1-LAKE-LIFECYCLE`（`I-V04.P6` ＋ `I-V21.P6`，同一会话续做）
- 登记日：2026-12-01
- 代码：`internal/serving/{version.go,dataset.go,dataset_identity_test.go,promotion_test.go}`、
  `internal/lake/{lifecycle.go,lifecycle_test.go}`；文档：`docs/api-schema.md` §1/§3 各补一句

## [T] 存量证据目录

- `E-V04-4` — 两态同 hash 对照表与判据实跑（`report.md`）+ 两轮破坏验证（`mutation.log`：hash 派生忽略日历、
  内容地址比较方向反转，逐字节还原前后 SHA256 均为 `847F0159…675B0A`）；
  `I-V04.P6` 生命周期腿随 D-05 落地（`lifecycle.md`：保留策略只出清单不删、压缩前后行数/内容 hash 不变、
  归档先复制后标记且失败保留原分区；`mutation.log` 第 3 轮把归档改成先删后复制 ⇒ 具名用例红、逐字节还原复绿）
- `E-V21-1` — 统一身份输出与 `evidence.CanonicalHash` 载荷对拍（`report.md`）；
  `I-V21.P2` 双向腿（`bidirectional.md`：§1 身份侧导出→导入同 hash、反向方向拒绝、不一致阻断；
  §5 = D-04 的 Parquet 腿：导出→导入同 hash、`export_id` 进格式、反向零写入、manifest 篡改阻断）；
  `mutation.log` 三轮（完备性分支抽掉 / 方向守卫反转 / 导入 hash 比较取反）
- `E-V21-3` — 转正有账可查 + 失败回滚（`report.md`，D-06）+ 三轮破坏验证（`mutation.log`：
  读回比较反转、回滚分支短路、口径键去掉 `adjustment_basis`，逐字节还原前后 SHA256 每轮一致）；
  `I-V21.P5` 快照回退腿随 D-08 落地（`fallback.md`：上一快照回退 + `Fallback` 标记、冻结返回零值
  `Dataset` 且错误含请求 hash 与候选、跨 `adjustment_basis` 反例不回退、最近 N 个索引上限）

## 口径与遗留（便于后续会话）

- 两态可比的 hash 只来自 D-01 的 `lake.Manifest.ContentHash`；`Dataset.Digest` 不冒充湖侧口径。
- `E-V21-1` 的 Parquet 双向导出腿已随 D-04 落地（2026-12-01）：`roundtrip.csv` 在 `E-V04-1/`，
  Parquet 约定补进 `E-V21-1/bidirectional.md` §5，未新建同 E-ID 的登记（R-F 保持绿）；
  Parquet 行唯一支持 `1d`（湖行只有 `trade_date`），盘中频率显式拒绝而不是静默丢时刻。
- `E-V21-3` 的 `I-V21.P5` 快照回退腿已随 D-08 落地（2026-12-01）：`fallback.md` 补进 `E-V21-3/`，
  未新建登记文件；冻结是 `ErrSnapshotFrozen` 这条错误（零值 `Dataset`），不设 `frozen` 字段。
- D-05 的归档腿（`I-V21.P6`）产物是 `E-V21-2/archive.md`：该 E-ID 的登记归 D-07 的登记文件，
  本文件不重复登记（R-F 保持绿）；破坏验证追加进该目录 `mutation.log` 第 2 轮，未新建登记文件。
- 宽表腿（真 TimescaleDB）归 D-22 / W1-02。
- 转正的目标端实现（湖 / 宽表 `PromotionSink`）与账本落库归后续有表 owner 的单；
  `ErrSnapshotFrozen` 的 HTTP 状态码 / 错误码登记归 `internal/httpapi` 的单（当前落 500 + 错误体）。
