# D-03 · 数据集统一身份与两态同 hash

- 会话/任务：D-03 `DATA-V2-W1-DATASET-IDENTITY`（`I-V04.P4`）＋ `I-V21.P1`；
  D-06 `DATA-V2-W1-PROMOTION-PATH`（`I-V21.P3`，同一会话续做）
- 登记日：2026-12-01
- 代码：`internal/serving/{version.go,dataset.go,dataset_identity_test.go,promotion_test.go}`；文档：`docs/api-schema.md` §1/§3 各补一句

## [T] 存量证据目录

- `E-V04-4` — 两态同 hash 对照表与判据实跑（`report.md`）+ 两轮破坏验证（`mutation.log`：hash 派生忽略日历、
  内容地址比较方向反转，逐字节还原前后 SHA256 均为 `847F0159…675B0A`）
- `E-V21-1` — 统一身份输出与 `evidence.CanonicalHash` 载荷对拍（`report.md`）；
  `I-V21.P2` 双向腿（`bidirectional.md`：§1 身份侧导出→导入同 hash、反向方向拒绝、不一致阻断；
  §5 = D-04 的 Parquet 腿：导出→导入同 hash、`export_id` 进格式、反向零写入、manifest 篡改阻断）；
  `mutation.log` 三轮（完备性分支抽掉 / 方向守卫反转 / 导入 hash 比较取反）
- `E-V21-3` — 转正有账可查 + 失败回滚（`report.md`，D-06）+ 两轮破坏验证（`mutation.log`：
  读回比较反转、回滚分支短路，逐字节还原前后 SHA256 均为 `747138A5…56D8F7`）

## 口径与遗留（便于后续会话）

- 两态可比的 hash 只来自 D-01 的 `lake.Manifest.ContentHash`；`Dataset.Digest` 不冒充湖侧口径。
- `E-V21-1` 的 Parquet 双向导出腿已随 D-04 落地（2026-12-01）：`roundtrip.csv` 在 `E-V04-1/`，
  Parquet 约定补进 `E-V21-1/bidirectional.md` §5，未新建同 E-ID 的登记（R-F 保持绿）；
  Parquet 行唯一支持 `1d`（湖行只有 `trade_date`），盘中频率显式拒绝而不是静默丢时刻。
- `E-V21-3` 的 `I-V21.P5` 快照回退腿归 D-08：请把 `fallback.md` 补进 `E-V21-3/`、在本文件追加说明，
  同样不要新建登记文件。
- 宽表腿（真 TimescaleDB）归 D-22 / W1-02。
- `DatasetIdentity` 下沉到 `Dataset` / 缓存条目、`Dataset` 的 `fallback`/`frozen` 字段归 D-08；
  转正的目标端实现（湖 / 宽表 `PromotionSink`）与账本落库归 D-04 及后续有表 owner 的单。
