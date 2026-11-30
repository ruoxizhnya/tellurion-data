# E-V21-2 · 两态一致性抽检（D-07 交付）

- 任务：D-07 `DATA-V2-W1-CONSISTENCY-AUDIT` ＝ `I-V21.P4`
- 代码：`internal/evidence/consistency.go`（新增）+ `internal/evidence/consistency_test.go`
- 判据来源：设计 §3 `E-V21-2`（`[R]`：报告 + 门禁）；派单 §D-07
- 门禁：`go test ./internal/repoguard -run TestV2Evidence -v`（本目录 `consistency.md` + 非空 `mutation.log`）

## 0. 两态与数据来源（真实数据，不是单测夹具）

| 态 | 来源 | 窗口 | 行数 | 输入 SHA256 |
|---|---|---|---|---|
| 湖（Parquet 侧的行内容） | D-01 夹具 `internal/lake/testdata/ohlcv_qfq_20260924_20261113.csv.gz`（由部署库 `market.ohlcv_daily_qfq` 导出） | 2026-09-24 ~ 2026-09-30 | 22,234 | `8843889D5EFDC16E5270D9D02A5557D92F6DEA249A8D576A1E501AD5152C32DC` |
| 宽表（PG 侧的行内容） | 部署库 `tellurion-next-pg-1:15432/tellurion` 的 `market.ohlcv_daily_qfq` 同窗口 `COPY` 导出 | 2026-09-24 ~ 2026-09-30 | 22,234 | `59E73E14D88D56A67AB10668AAB093EEA5DD08C2F9E89F20E2EFF0A821DE1696` |

宽表导出语句（在容器内执行，与修正后的夹具同列、同一 `visible_at` 时区口径）：

```sql
\copy (select symbol, trade_date, open, high, low, close, volume,
              coalesce(turnover,0) as turnover, coalesce(trade_days,0) as trade_days,
              to_char(visible_at at time zone 'Asia/Shanghai', 'YYYY-MM-DD"T"HH24:MI:SS+08:00') as visible_at
       from market.ohlcv_daily_qfq
       where trade_date between date '2026-09-24' and date '2026-09-30'
       order by trade_date, symbol) to '/tmp/d07_wide.csv' with (format csv, header true)
```

两侧行都还原成 `internal/lake.Row` 的同一 JSON 形状，再逐键（`symbol|trade_date`）交给
`evidence.CanonicalHash` 求内容 hash——两态各算一套 hash 正是本条要避免的事。

## 1. 抽检结果（实跑）

- 抽样比例：`0.05`
- 固定种子：`20261201`
- 比对键总数：`22234`
- 抽样样本数：`1112`
- `mismatch=0`
- PIT 排除：未知可见性 `0` 行、未来可见 `0` 行（本次为离线全窗口核对，未设 `as_of`）

22,234 个「标的×交易日」键里按固定种子抽 1,112 个，两态内容 hash 全部一致；
报告的不一致清单为空。抽样是确定性的（`sha256(seed|key)` 排序后取
`ceil(ratio*N)` 条），同一输入与种子复跑得到同一批样本。

## 2. 不一致必须阻断（具名用例）

`go test ./internal/evidence -run TestConsistencyAudit -v` 覆盖：

- `TestConsistencyAudit`：全一致 ⇒ `mismatch=0`，报告含比例/种子/样本数；
- `TestConsistencyAuditDetectsMutatedRow`：人为把宽表一行 `close` 改掉 ⇒ 返回
  `ErrConsistencyMismatch`，报告点名 `600519.SH / 2026-11-03` 并带两侧不同 hash；
- `TestConsistencyAuditTreatsMissingSideAsMismatch`：键只在一侧出现 ⇒ `missing_on_wide`，
  不当作一致；
- `TestConsistencyAuditRejectsDuplicateKeys`：同键两行 ⇒ `ErrConsistencyInput`（不挑一行）；
- `TestConsistencySamplingIsDeterministic`：输入顺序打乱后抽到的键不变；
- `TestConsistencyAuditAppliesPITFilter`：未知/未来可见性被排除并计数，不静默丢行。

## 3. 口径与遗留

- 本包只**读** `internal/store/availability.go` 的 PIT 谓词语义（`visible_at` 为空 ⇒ 未知、
  晚于 `as_of` ⇒ 未来），不 import `store`，也不改 `PITGate` 签名。
- 湖侧内容地址的唯一来源仍是 D-01 的 `lake.Manifest.ContentHash`；本条报告比对的是
  「按同一行形状还原后的内容 hash」，不拿 `Dataset.Digest` 或 `dataset_snapshot_hash`
  冒充湖内容地址（D-03 已登记三者口径不同）。
- 未覆盖：真实生产库的定时抽检调度不在本条（本条交付审计函数与证据）；宽表侧真实
  TimescaleDB 的两态同 hash 证据归 D-22（`E-V44-1/wide-table.md`、`two-state-hash.csv`）。
