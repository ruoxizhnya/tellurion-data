# E-V44-1 · 文件湖往返（I-V44.P1 / D-21）

- 任务：D-21 `DATA-V2-W1-V1-LAKE-EVIDENCE`（`I-V44.P1`）
- 实现：复用 D-01 的 `internal/lake`（本条不新增实现）
- 证据：本文件 + `identity.md` + `matrix-summary.md` + `mutation.log`

## 1. 本次独立实跑（真实 Timescale → 湖 → 读回）

数据源是真实 Timescale 实例 `tellurion-timescale-verify:15433` 的
`v04_hypertable_test.market.ohlcv_daily_qfq`（60 行 / 2 标的 / 30 个交易日，
2026-01-05 ~ 2026-02-13）。不是夹具、不是单测构造：

```text
输入 CSV：d22_rows.csv（psql COPY，60 行）
落湖：market.ohlcv_daily_qfq/2026-01-05_2026-02-13/26483636….parquet
row_count=60
data_bytes=4534
compression=snappy
content_hash=26483636eade38b62804fb1dcb2cec7b56adbea80ce785500a4b8d96dc59095d
parquet sha256=87CB72943CF1C011BFAF486C349F529C247D967AE01786D37605713DE260F44C
manifest sha256=CE50553EE441717FEA84329862F3A53EA4632F1A3A4BF75A606833FAC2119EE7
读回：lake.ReadHeap 复算内容 hash = 26483636…095d（与 manifest 一致，否则 ErrHashMismatch）
```

- 写 → 读 → 复算三步的 `ContentHash` 相同；manifest 行数 60 == Parquet 行数 60；
  分区坐标 `2026-01-05_2026-02-13` 由行首末交易日推出。
- manifest 的 `visible_at` 口径：`visible_at_unix_nano <= as_of`（ADR-049 D6）。
- 行内容 hash 口径：`schema_version + dataset + 排序后的行` 的 canonical JSON 取 sha256；
  创建时间、文件名、压缩编码不进 hash。

## 2. 全量真实夹具（D-01 既有实跑，交叉引用）

D-01 已用同一实现跑过部署库导出的 31 个交易日、172,581 行真实数据：

- 夹具：`internal/lake/testdata/ohlcv_qfq_20260924_20261113.csv.gz`，4,272,532 字节，
  sha256 `8843889D5EFDC16E5270D9D02A5557D92F6DEA249A8D576A1E501AD5152C32DC`；
- 落湖文件：`market.ohlcv_daily_qfq/2026-09-24_2026-11-13/1bf04b90…dd421931.parquet`，
  5,543,820 字节，内容 hash `1bf04b90…dd421931`（见 `reports/v2/E-V04-1/report.md` §3）。

本条不重复粘贴 D-01 的单测输出；它只作为「同一实现、更大规模」的交叉引用。
本条自己的证据是 §1 的独立实跑（真实 Timescale 行，写入/读回/复算）。

## 3. 与身份、矩阵的关系

- 湖侧内容地址已由 `identity.md` 的 `WithLakeContent` 封进 `DatasetIdentity`，
  `LakeContentHash` 非空；`SameSnapshotAs` 与宽表侧对账通过。
- 24 项资产矩阵摘要见 `matrix-summary.md`（来源 `E-V05-1/coverage-matrix.csv`，
  不重算、不改写覆盖状态）。

## 4. 未覆盖 / 边界

| 项 | 状态 | 归属 / 重开条件 |
|---|---|---|
| 湖生命周期（保留 / 压缩 / 归档） | 未覆盖 | D-05（`I-V04.P6`） |
| 湖不可用时的 V1 阻塞演练 | 未覆盖 | 需要故障注入环境；当前只验证了正常往返与读回 hash 校验 |
| 全量 172,581 行本轮未重跑 | 未重跑 | 引用 D-01 实跑；本条以 60 行 Timescale 真实数据独立验证机制 |
| V1 五要素中的事件引擎 / 风控防火墙（P3/P4） | 未覆盖（W2） | `I-V44.P3/P4`；E-V44-1 在 W1 只请求证 P1/P2，不得在本报告宣称 P3/P4 通过 |
