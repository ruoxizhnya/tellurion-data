# E-V44-1 · 身份与湖侧内容地址（I-V44.P1 / D-21）

- 任务：D-21 `DATA-V2-W1-V1-LAKE-EVIDENCE`（`I-V44.P1`）
- 实现：复用 D-03 的 `serving.DatasetIdentity` 与 D-01 的 `lake.Manifest`
- 数据：同 `lake-roundtrip.md` §1 的 60 行真实 Timescale 数据（2 标的 × 30 交易日）

## 1. 六分量与 `dataset_snapshot_hash`

| 分量 | 值 |
|---|---|
| universe | `000001.SZ`, `600519.SH` |
| universe_hash | `c1a53ae39cd110ff4963a57b0485c37d5e0196959c3a5b57f25215fdc1ae127a` |
| window | `2026-01-05` ~ `2026-02-13` |
| frequency | `1d` |
| data_version | `1d:2026-02-13+n=60#c=455de392fedb813a` |
| calendar_hash | `e333c8b58a8bf8ec40d43acf0eee98ce0ac402ca03f6bfcd5507e2a50d9fe69a` |
| adjustment_basis | `qfq` |

由 `Metadata.Identity(calendar, sampling)` 派生（唯一路径：
`contracts.DatasetSnapshotInput.Hash()`）：

```text
dataset_snapshot_hash = 94c7fc93e1c6da2f60fd2fff07aaf2e3ef95d74b755f3fbb918ed001697e1d2c
sampling = rows 60, symbols 2
```

`sampling` 只是观测，不进 hash：同一六分量换采样口径仍然是同一个
`dataset_snapshot_hash`（D-03 的既有口径）。`ContentDigest` 未在本报告重复打印；
它是采样观测，不是 hash 分量。

## 2. 湖侧内容地址与两态对账

`DatasetIdentity.WithLakeContent(lake.Manifest)` 把湖侧内容地址封进身份：

```text
lake content_hash = 26483636eade38b62804fb1dcb2cec7b56adbea80ce785500a4b8d96dc59095d
LakeContentHash   = 26483636eade38b62804fb1dcb2cec7b56adbea80ce785500a4b8d96dc59095d
SameSnapshotAs(wide identity with same content hash) = nil
```

- `WithLakeContent` 先判可比：manifest 自洽、采样行数 60 == manifest 行数 60、
  分区 `2026-01-05_2026-02-13` 在身份窗口内；任一不符即 `ErrIdentityMismatch`。
- 宽表侧身份的 `LakeContentHash` 用同一份行的湖内容 hash 口径复算
  （`two-state-hash.csv` 的 `content_hash`），与湖侧逐字节相等。
- `dataset_snapshot_hash` 在湖/宽表两侧相等：`94c7fc93…e1d2c`。

## 3. 口径说明

- `AsOf` 不在六分量里（`DATA-V2-SNAPSHOT-ASOF-NOT-IDENTITY`），本报告不拿
  `as_of` 变化冒充身份变化。
- 湖内容地址只从 `lake.Manifest.ContentHash` 搬运，不在 serving 侧重算
  （口径唯一在 `internal/lake`）。
- 本条不声称 V1 五要素的 P3/P4（事件引擎 / 风控防火墙）已通过；它们归 W2。
