# D-03 · 数据集统一身份与两态同 hash

- 会话/任务：D-03 `DATA-V2-W1-DATASET-IDENTITY`（`I-V04.P4`）＋ `I-V21.P1`
- 登记日：2026-12-01
- 代码：`internal/serving/{version.go,dataset.go,dataset_identity_test.go}`；文档：`docs/api-schema.md` §1/§3 各补一句

## [T] 存量证据目录

- `E-V04-4` — 两态同 hash 对照表与判据实跑（`report.md`）+ 两轮破坏验证（`mutation.log`：hash 派生忽略日历、
  内容地址比较方向反转，逐字节还原前后 SHA256 均为 `847F0159…675B0A`）
- `E-V21-1` — 统一身份输出与 `evidence.CanonicalHash` 载荷对拍（`report.md`）+ 一轮破坏验证
  （`mutation.log`：抽掉 `calendar_hash` 完备性分支）

## 口径与遗留（便于后续会话）

- 两态可比的 hash 只来自 D-01 的 `lake.Manifest.ContentHash`；`Dataset.Digest` 不冒充湖侧口径。
- `E-V21-1` 的 `I-V21.P2`（双向导出）腿归 D-04：D-04 请把 `bidirectional.md` **补进本目录**并在本文件追加说明，
  不要新建同 E-ID 的登记（R-F 会红）。
- 宽表腿（真 TimescaleDB）归 D-22 / W1-02。
- `DatasetIdentity` 下沉到 `Dataset` / 缓存条目归 D-08；转正记录归 D-06。
