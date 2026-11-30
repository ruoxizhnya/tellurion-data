# E-V44-1 · 宽表（Timescale）真实证据（I-V44.P2 / D-22）

- 任务：D-22 `DATA-V2-W1-V1-WIDE-EVIDENCE`（`I-V44.P2`）
- 实例：`tellurion-timescale-verify`（独立 project，`127.0.0.1:15433`，未触碰 `tellurion-next`）
- 库：`v04_hypertable_test`；表：`market.ohlcv_daily_qfq`
- SQL 原文与输出：`explain.txt`；行数抽样：`row-sample.csv`；两态 hash：`two-state-hash.csv`

## 1. 实例与扩展（`pg_extension`）

```text
PostgreSQL 16.6 on x86_64-pc-linux-musl
   extname   | extversion
-------------+------------
 plpgsql     | 1.0
 timescaledb | 2.17.2
```

`timescaledb` 扩展已安装且版本可读；扩展缺失时按 ADR-047 D3/D7 应启动失败，
本次实例具备扩展。

## 2. hypertable 与 chunk（`hypertables`）

```text
 hypertable_name | num_chunks
-----------------+-----------
 ohlcv_daily_qfq |          3
```

```text
    chunk_name     |      range_start       |       range_end
-------------------+------------------------+------------------------
 _hyper_3_11_chunk | 2025-12-08 00:00:00+00 | 2026-01-07 00:00:00+00
 _hyper_3_12_chunk | 2026-01-07 00:00:00+00 | 2026-02-06 00:00:00+00
 _hyper_3_13_chunk | 2026-02-06 00:00:00+00 | 2026-03-08 00:00:00+00
```

## 3. chunk 裁剪（`EXPLAIN`）

查询只取 2026-01-20 一天：

```sql
EXPLAIN (ANALYZE, BUFFERS)
SELECT symbol, trade_date, open, high, low, close, volume
FROM market.ohlcv_daily_qfq
WHERE trade_date = DATE '2026-01-20'
ORDER BY symbol;
```

实际计划只扫描 `_hyper_3_12_chunk`（该日落在 `[2026-01-07, 2026-02-06)`）：

```text
 Sort  (cost=4.47..4.48 rows=3 width=102) (actual time=0.067..0.068 rows=2 loops=1)
   Sort Key: _hyper_3_12_chunk.symbol
   ->  Bitmap Heap Scan on _hyper_3_12_chunk  ...
         Recheck Cond: (trade_date = '2026-01-20'::date)
         ->  Bitmap Index Scan on _hyper_3_12_chunk_ohlcv_daily_qfq_trade_date_idx
               Index Cond: (trade_date = '2026-01-20'::date)
```

3 个 chunk 中只出现 `_hyper_3_12_chunk`，`_hyper_3_11_chunk` 与
`_hyper_3_13_chunk` 未被扫描——这就是 chunk exclusion 的直接证据。
TimescaleDB 2.17.2 的计划文本没有额外打印 `Chunks excluded during startup`
一行，因此以「计划里只有一个 chunk」+「chunk 区间表」交叉取证，不伪造该行。

## 4. 行数抽样

```text
 rows | symbols | days |    min     |    max
------+---------+------+------------+------------
   60 |       2 |   30 | 2026-01-05 | 2026-02-13
```

`row-sample.csv` 是同一窗口的 60 行 `COPY` 抽样（2 标的 × 30 交易日，
含 `visible_at`）；不是手写样例。

## 5. 两态同 hash（湖 ↔ 宽表）

```text
state,dataset_snapshot_hash,data_version,content_hash,rows,symbols,...,match
lake ,94c7fc93…e1d2c,1d:2026-02-13+n=60#c=455de392fedb813a,26483636…095d,60,2,…,yes
wide ,94c7fc93…e1d2c,1d:2026-02-13+n=60#c=455de392fedb813a,26483636…095d,60,2,…,yes
```

- 湖侧：D-01 的 `lake.Writer` 写 60 行 → `lake.ReadHeap` 复算
  `content_hash = 26483636eade38b62804fb1dcb2cec7b56adbea80ce785500a4b8d96dc59095d`；
- 宽表侧：同一批 60 行按湖的同一 canonical 口径
  （`schema_version + dataset + 排序后的行`）复算，得到同一 hash；
- `dataset_snapshot_hash` 两侧相同：`94c7fc93e1c6da2f60fd2fff07aaf2e3ef95d74b755f3fbb918ed001697e1d2c`；
- 完整对照表见 `two-state-hash.csv`，身份明细见 `identity.md`。

## 6. 未覆盖 / 边界（不得写成通过）

| 项 | 状态 | 归属 / 重开条件 |
|---|---|---|
| V1 五要素的事件引擎（P3） | 未覆盖（W2） | `I-V44.P3`；本报告只覆盖 P1/P2 |
| V1 五要素的风控防火墙（P4） | 未覆盖（W2） | `I-V44.P4`；四闸门证据归 W2 |
| 跨仓（core）侧 `dataset_snapshot_hash` 实跑对账 | 未在本条重跑 | D-03 / E-V21-1 已交 contracts 侧 parity；本条只对湖/宽表两态做同 hash |
| 生产库 `tellurion-next-pg-1` 的 Timescale 化 | 未覆盖 | 本条用独立 verify 实例；生产拓扑迁移不在 D-22 |
| 大规模行数（百万级）的 chunk 裁剪 | 未覆盖 | 本条 60 行 / 3 chunks 足以证明计划裁剪；规模压测归性能任务 |
