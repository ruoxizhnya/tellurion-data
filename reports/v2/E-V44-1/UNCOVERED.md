# E-V44-1 · 覆盖状态说明（历史声明）

- 任务：D-21 / D-22 `DATA-V2-W1-V1-{LAKE,WIDE}-EVIDENCE`（`I-V44.P1/P2`）
- 当前状态：**P1/P2 已覆盖**。真实证据见同目录 `lake-roundtrip.md`、`identity.md`、
  `matrix-summary.md`、`wide-table.md`、`explain.txt`、`row-sample.csv`、`two-state-hash.csv`。
- P3/P4（事件引擎 / 风控防火墙）仍**未覆盖**，归 W2 的 `I-V44.P3/P4`；本目录不宣称它们通过。

## 原因（原未覆盖声明）

W1 施工前湖/宽表证据未落地。该前置已满足：湖侧 60 行真实 Timescale 数据写读复算
`content_hash=26483636…095d`；宽表侧 Timescale 2.17.2 / 3 chunks / `EXPLAIN` 只扫
`_hyper_3_12_chunk`；两态 `dataset_snapshot_hash=94c7fc93…e1d2c` 相同。

## 重开条件

若上述证据文件被删除或失效，或 `go test ./internal/repoguard -run TestV2Evidence -v`
不再能覆盖 `E-V44-1`，则 P1/P2 回到未覆盖状态；P3/P4 始终以 W2 的 E-V44-1 证据为准。
