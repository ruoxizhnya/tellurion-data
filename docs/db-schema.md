---
status: active
last-verified: 2026-12-06
verified-by: 2026-12-06 V3.0 M0 `UniverseSpec` owner 落地：新增 `market.universe_specs`（不可变版本账，主键 `(universe_id, version)` + `content_hash` 唯一；`canonical TEXT` 为内容真源，派生列 `registration_mode/evidence_eligibility/pit_assertion` 由库层 CHECK 钉在 `retrospective_replay/research_only/not_asserted`），`TableNames()` 33 → 34，新增 §1.9 与 §9.1 一行；此前：2026-12-01 D-20（隔夜指标源）落地：新增 `market.overnight_indicators`（`usd_cnh` / `us10y` / `a50` / `vix`，`source` 参与身份），`TableNames()` 32 → 33，新增 §1.8 与 §9.2 一行（⏸ 零写者）；盘前三态口径归 `internal/ingest/overnight.go`（海外一律「未覆盖」，ADR-049 D5）；此前：2026-12-01 D-15（数据宽度补项）落地：新增 `market.margin_trading` / `market.share_unlock` / `market.share_pledge` / `market.etf_shares` 四表与 `market.daily_basic` 三列（`total_share` / `float_share` / `free_share`，幂等 `ADD COLUMN`），`TableNames()` 28 → 32，新增 §1.7 与 §9.2 四行（⏸ 零写者），宽度矩阵见 `reports/v2/E-V16-1/width-matrix.csv`；此前：2026-12-01 D-14（ADR-050 合约/条款四类型）落地：新增 `market.contracts` / `market.term_structure_points` / `market.clause_states` 与 `market.stocks` 四列，`TableNames()` 25 → 28，新增 §1.6 与 §9.2 三行；此前：2026-11-30 as-built 对账：订正 §9.4 历史句的"22 张"为"X1d 当时 22 张，此后新增 3 张，现为 25 张"；此前：2026-11-30 文档复核（新增 v2 目标指针 / 目标增量节与本次治理修复；仅文档复核，未重验代码现状）；此前：裁决 ⑰ 施工 —— `market.index_daily` 撤认领：本仓 `internal/schema` 的 DDL / `TableNames()` 条目 / C 集豁免三处删除，`TableNames()` 23 → 22 张，新增守卫 `TestIndexDaily_IsNotOwnedByThisRepo`；§1.1 / §6.2 / §7 / §8 同步订正。真 PG 重放腿复跑（`TestSchemaReplay_TwoRunsLeaveShapeUnchanged` PASS）
---

# DB Schema — tellurion-data

> **所有权声明**：本仓**拥有 `market` 与 `ingest` 两个 schema 的 DDL**，是这两组表的唯一写者。其他仓（core / agent / analytics / strategy）只经 API 读。
> **唯一例外（裁决 ⑰，2026-11-10 已施工）**：`market.index_daily` 的 DDL 与写权都在 core（`tellurion:pkg/storage/index_daily.go`），本仓**不建表、不登记、不认领**（两套 DDL 形状不同，先建表者定形）。
> 上级依据：`tellurion:docs/design/qt-decoupling/data-service-contract-and-ownership.md` §1 —— **DDL 只有一个 owner**，同一个 PG 实例、每服务一个 schema，将来拆库是"按 schema 搬走"而不是重写。
> 本文件是本仓表结构的**唯一真相源**：代码里的建表语句与它不一致时，**改代码**；要改表结构，先改本文件（结构级变更还要立 ADR）。

## 1. 归属表

> **表名来自实测**：对 core 的内联 DDL（`pkg/storage/*.go` 的 `CREATE TABLE IF NOT EXISTS`）与 `migrations/` / `docs/migrations/` 做了全量 `grep`（2026-10-20）。左列是**今天的真实名字**，右列是迁移后的归属。
> **不按类型名臆造表名**：本文档早期版本写过 `market.ohlcv` / `market.symbols` / `ingest.data_sync_state` 这类"听起来对"的名字，实际一个都不存在，已全部换成真名。

### 1.1 行情与参考数据（目标：`market`）

| 真实表 | 内容 |
|---|---|
| `global_ohlcv` | 日线行情主表（含复权口径） |
| `ohlcv_minute` | 分钟线 |
| `ohlcv_daily_qfq` | 前复权日线（派生表） |
| `adjust_baseline_changes` | 复权基准账本（**append-only**，ADR-0011）：每个 symbol 的基准日/基准因子 + 变更历史（`previous_*`、`reason`）。qfq 的基准由它固定，不随取数窗口漂移 |
| `market.index_daily` | 指数日线（**已是 `market.` 前缀**；**owner = core，本仓不认领**，见 §7） |
| `dividends` / `splits` | 分红 / 拆股（公司行为） |
| `trading_calendar` | 交易日历 |
| `stocks` | 标的（内外部代码映射；含 `delist_date`，供历史票池 / survivorship 过滤） |
| `index_constituents` | 指数成分 |

> **摘除认领**：`backtest_adjustment_anchors`（回测复权锚点）**已划归 core 回测域（2026-10-21 裁决）；本仓不认领** —— 写者是 `tellurion:pkg/backtest/adjustment_snapshot.go`（起跑冻结/回填锚点），不是本仓行情同步，不随 `market` 迁移（详见 `tellurion:docs/design/qt-decoupling/data-service-contract-and-ownership.md` 归属表）。

### 1.6 合约与条款（ADR-050，2026-12-01 · D-14）

| 真实表 | 内容 |
|---|---|
| `stocks`（扩列） | `Instrument` 落点：`asset_class` / `currency` / `board` / `lot_size` 以幂等 `ADD COLUMN` 前滚，不新建第二张标的主表；`instrument_id` 与 `symbol` 一一映射 |
| `contracts` | `Contract`：`contract_id`（`<exchange>:<symbol>`，全局唯一）主键、`instrument_id`、`contract_type`、`multiplier`（>0）、`currency`、`maturity_date`，期权专属 `strike` / `exercise_style` 可空 |
| `term_structure_points` | `TermStructure`：主键 `(curve_id, instrument_id, as_of, tenor, source)`（`source` 参与身份，跨源差异不做后者覆盖前者）；`tenor` 走固定词表 + `expiry:<YYYY-MM-DD>` |
| `clause_states` | `ClauseState`：主键 `(contract_id, clause_type, version)`，`as_of` 建索引；五态 `announced`/`pending`/`triggered`/`exercised`/`expired`，`triggered` 及之后必须带 `evidence_ref` |

> 三张新表**只由本仓 DDL 建在 `market`**（不经 `public`），因此不进 `migrations/0001_x1d_set_schema*` 那次历史搬迁的冻结清单。模型冲突（同 ID 不同语义）**拒绝迁移、不做 upsert**（ADR-050 §D3）。

### 1.7 现有资产宽度补项（D-15，`I-V16.P2`）

| 真实表 | 内容 |
|---|---|
| `margin_trading` | 两融日频明细：融资余额/买入/偿还（`rzye`/`rzmre`/`rzche`）与融券余额/余量/卖出/偿还（`rqye`/`rqyl`/`rqmcl`/`rqchl`）+ `rzrqye`；身份 `(ts_code, trade_date, source)` |
| `share_unlock` | 限售解禁：`ann_date`（可见性锚点）与 `float_date`（事件日）双时间、`float_share`/`float_ratio`/`holder_name`/`share_type`；身份 `(ts_code, float_date, holder_name, source)` |
| `share_pledge` | 股权质押：按公告日的 `pledge_share`/`pledge_ratio`（含 `holder_name`）；身份 `(ts_code, ann_date, holder_name, source)` |
| `etf_shares` | ETF 份额：`total_share`（`unit` 固定 `share`）；身份 `(ts_code, trade_date, source)` |
| `stocks` 之外的 `daily_basic`（扩列） | `total_share` / `float_share` / `free_share` 三列以幂等 `ADD COLUMN` 前滚，不改既有列类型/单位；上游未回即 NULL（缺失≠0） |

> 四张新表**只由本仓 DDL 建在 `market`**，不进 0001 冻结清单（白名单逐表登记理由见
> `internal/schema/migration_sql_test.go`）。本轮只落表列与声明字段，**取数与写面未接入**：
> 宽度矩阵 `reports/v2/E-V16-1/width-matrix.csv` 逐字段标「已接入 / 未接入」，上游有而本仓
> 不建的字段显式写「未接入」，不以空表冒充已接入。

### 1.8 隔夜指标（D-20，`I-V32.P1`）

| 真实表 | 内容 |
|---|---|
| `overnight_indicators` | 隔夜指标 `usd_cnh` / `us10y` / `a50` / `vix`：`indicator_code`（CHECK 词表）、`trade_date`、`value`、`unit`、`source`、`ingest_time`、`data_version`；身份 `(indicator_code, trade_date, source)`——同一指标跨源差异不做后者覆盖前者 |

> **盘前可见性不落这张表**：海外指标的 `ingest_time` 不是 A 股盘前可见时刻（ADR-049 D5）。
> 三态口径在 `internal/ingest/overnight.go`：源缺失 ⇒「不可用」，海外指标 ⇒「未覆盖」
> （不给 true/false），境内日历指标 ⇒「可见」。阈值判定归 risk（`I-V32.P2`），不在本仓。
> 表本身本轮**零写者**（§9.2），取数与写面另单。

### 1.9 研究协议登记（V3.0 M0 `UniverseSpec`，2026-12-06）

| 真实表 | 内容 |
|---|---|
| `universe_specs` | `UniverseSpec` 的不可变版本账：`universe_id` / `version` / `content_hash` / `canonical TEXT` / `registration_mode` / `evidence_eligibility` / `pit_assertion` / `created_at`；主键 `(universe_id, version)`，`content_hash` 唯一 |

> **口径（设计 `tellurion-docs:docs/design/v3-0-m0-implementation-design.md` §4.2）**：
> 本表是 **data owner** 的登记账，只插不改——没有 `updated_at`、没有 UPDATE 端点，修订只能新版本；
> `canonical` 是 contracts/research 产出的规范字节（不含 `content_hash`），读面必须重算并逐字节对拍。
> 派生列只是 SQL 层可见性，库层 CHECK 把 M0 的诚实口径钉死：
> `registration_mode='retrospective_replay'`、`evidence_eligibility='research_only'`、
> `pit_assertion='not_asserted'`。显式 50 票名单**不是**历史 Universe PIT 合格，bar 读取仍走
> `ReadBarsAsOf`（ADR-049）。本表不建通用研究平台：`ResearchSpec` / `LabelSpec` / `ResearchProtocol`
> 分别归 orchestration / analytics，不在本仓复制。

### 1.2 基本面

| 真实表 | 内容 |
|---|---|
| `stock_fundamentals` | 基本面**宽表**（PE/PB/PS/ROE…），带 `available_date` —— 它是**生成列** `COALESCE(ann_date, trade_date)`，即"披露日缺失时退化成报告期截止日"。这条兜底正是 §3 红线 3 点名的形状，且让任何"`available_date` 非空"式判据恒真 ⇒ 见 §6.3 的单独一条 |
| `fundamentals_detail` | 基本面**逐字段行存 + PIT**（契约 C1，与宽表并存不复用） |

> **宽表归属（2026-11-12，ADR-0012）**：`stock_fundamentals` 的**写点已收编到本仓**——物理表 `market.stock_fundamentals`（`internal/schema/market.go`），写者 `store.ReferenceWriter.UpsertFundamentals`（作业类型 `fundamentals`）。core `public.stock_fundamentals` 的写者随 `pkg/data` 退役、当前 0 行，**待 core 改读 `market.stock_fundamentals` 后退役**；`fundamentals_detail` 仍不归本仓。

### 1.3 因子（不属本仓）

> **归属现状（2026-11-11 订正；2026-11-12 增至 25 张；2026-12-01 ADR-050 增至 28 张；同日 D-15 宽度补项增至 32 张、D-20 隔夜指标增至 33 张；2026-12-06 M0 `UniverseSpec` 登记账增至 34 张）**：本仓 `internal/schema/schema.go` 的 `TableNames()` 实测 **34 张表**（`market` 30 + `ingest` 4），全部是 `ingest.*` / `market.*`，**不含任何 `factor_*`**。下表列的是因子域的历史/目标说明，**不是本仓物理表清单**；这些表的物理 DDL 与写者今天都在 `tellurion`（core）的 `public` schema。

| 表 | 内容与今天的 owner |
|---|---|
| `factor_definitions` | 因子定义（库中公式 + `version_hash`）；DDL/写者在 core（`tellurion:pkg/storage/postgres.go`、`factor_definition.go`） |
| `factor_cache` | 因子值缓存；**已于 2026-11-12 删表**（core `CORE-FACTOR-CACHE-RETIRE`，Migration 066 `DROP TABLE`）；因子值按 ADR-037 在 run setup 现场求值并物化到 run 级内存，**不得重建** |
| `factor_returns` | 因子分组收益；owner = **core**（ADR-038），物理在 core `public`，写方法在 `tellurion:pkg/storage/cache.go`，但**非测试零调用**；本仓不认领 |
| `ic_analysis` | 因子 IC 分析结果；owner = **core**（ADR-038），物理在 core `public`，读写方法均**零调用**；本仓不认领 |
| `factor_hypothesis` | 因子假设登记；**owner = `tellurion-agent` 的 `ai.factor_hypothesis`**（U8 裁决 + 代码实测），core 的 `public.factor_hypothesis` 已退役 |
| `factor_registrations` / `factor_registration_audit` / `factor_mining_records` | 因子注册审计 / 挖掘留痕；DDL 与写者在 core（`tellurion:pkg/storage/factor_registration.go`、`mining.go`） |

> **SPEC-R-02（2026-11-11 订正）**：因子域**不再认领为本仓所有**。`ADR-037` 判 `factor_cache` owner=core、消费点按需求值；裁-14 与 `dataflow` 不变量 7 判 data 不提供因子读面。`factor_hypothesis` 已归 `tellurion-agent`；`factor_returns` / `ic_analysis` 由 **ADR-038** 裁决归 core（与因子值同源），在任何情况下都**不迁入本仓、不新增写者**。
>
> **历史**：2026-10-25 U8 已把 `factor_hypothesis` 改判给 agent；原 SPEC-R-02 的"唯一 owner = data"是过期快照，已被 ADR-037 与裁-14 取代。

### 1.4 专题数据

| 真实表 | 内容 |
|---|---|
| `sectors` / `stock_sector_map` | 行业与成分映射 |
| `limit_up_pool` / `top_list` / `capital_flow` / `hot_search` / `realtime_quote` | 涨停池 / 龙虎榜 / 资金流 / 热搜 / 实时快照 |
| `news` / `announcements` | 新闻 / 公告 |
| `market_activity` | 市场活跃度 |
| `daily_basic` | **行情面估值截面**（`pe` / `pe_ttm` / `pb` / `ps` / `ps_ttm` / `dv_ratio` / `total_mv` / `circ_mv`），主键 `(ts_code, trade_date)`；PIT 判据是 `trade_date`（收盘后可见），与财报表的 `available_date` 分表，见 ADR-0012 追加节 |
| `quant.sw_industry_tree` / `quant.industry_vitality` | 申万行业树 / 行业活力（**已在 `quant` 前缀下**） |
| `quant.supply_chain_edge` / `quant.etf_constituent` / `quant.macro_series` | 产业链边 / ETF 成分 / 宏观序列 |

### 1.5 原始与同步

| 真实表 | 内容 | 今天在哪 |
|---|---|---|
| `ingest.raw` | 原始落库（未归一化，**已是 `ingest.` 前缀**） | ✅ 已归位 + **证据归档面已落地（2026-11-12，ADR-0010）**：写者 `store.EvidenceStore`（`POST /api/ingest/raw`），读方 `GET /api/evidence[/{content_hash}]`；落库前脱敏、保留期见 §9.5 |
| `sync_jobs` / `sync_schedules` | 同步任务与调度 | ✅ **已归位（2026-11-10，X1c）**：本仓 DDL 建 `ingest.sync_jobs` / `ingest.sync_schedules`，读写者只有 `internal/sync`；core 的 `pkg/storage/sync_jobs.go` 已随 `a96d836` 删除，`public.*` 物理残留已由 X1d 迁移脚本搬入（2026-11-10 便携演练见 `docs/archive/x1d-local-replay-2026-11-10.md`；系统实例 `127.0.0.1:5432` 同日按新结构整库重建，见 `docs/archive/system-pg-init-2026-11-10.md`）。2026-11-12 起含租约列 `lease_until`（心跳/回收/停机交还口径见 §9.7） |
| `data_migrations` | 迁移记录 | 无前缀 → 目标 `ingest`（本仓 DDL 已建 `ingest.data_migrations`） |

**红线**：`market` / `ingest` 只有本仓写；出现第二个写者 = 边界已腐化。

> **✅ 2026-11-10 终局（取代 2026-10-25 的过渡口径）**：core 的数据面写点在 `a96d836`（2026-11-08）随 `pkg/data` / `cmd/data` 整体删除而**归零**（`pkg/storage/ohlcv.go` / `sector.go` / `ingest_raw.go` / `stocks.go` / `calendar.go` 均已删除）；core 非测试代码对 `market.*` / `ingest.*` 的写点只剩裁决 ⑰ 显式留给 core 的 `market.index_daily`（`pkg/storage/index_daily.go`），它不属本仓 22 张表。物理 `SET SCHEMA` 已于 2026-11-10 在本机实例执行（22 表、`public` 归零、`verify.sql` 22/22），详见 §9 与 `docs/archive/x1d-local-replay-2026-11-10.md`。判点数仍以 grep 为准（§9.4 给出可复跑的 grep 口径）。

> **迁移不是改名**：X1d 的头号目标是"单一写者"，不是"统一前缀"。今天多数表无前缀（落默认 schema），搬进 `market` 要动所有读方 —— 分批进行，每批都要过对拍。

## 2. 只读输入（不属于本仓，禁止写入）

| 数据 | 真实 owner |
|---|---|
| 回测结果（`BacktestResult` / 指标） | core（2026-10-21 裁决：单一写者；orchestration 只经 API 读） |
| 风控规则与快照 | `tellurion-risk` |
| 策略定义与 artifact | `tellurion-strategy` |
| 实验与研究数据 | `tellurion-agent`（`ai.*`） |

本仓**不读**这些表，也不 join 它们。

## 3. 红线

1. **单一写者**：`market` / `ingest` 只有本仓写；出现第二个写者 = 边界已腐化。
2. **`visible_at` 必填**：缺失即拒收（`ErrVisibleAtMissing`）。它是防前视的**第二道防线**。⚠️ 2026-10-24（X1d）起**门与列都已落地**（`GatePoints` + `VisibleAtStatements()`；PG 回填 2026-11-10 在本机实例执行）；执法点、加列范围（哪些表在门外）与上线次序见 **§6**，不在 §6 的范围里"默认已被这条红线管住"。
3. **`visible_at` 的锚点必须是"披露日"，不是"报告期截止日"**：财报拿报告期末当锚点 = 把前视洞放回来。
4. **不许逐 bar / 逐笔远程**：延迟预算不允许；高频路径在 core 进程内。
5. 归一化在 connector 侧完成，**不许把原始字段泄漏进协议**。

## 4. 建表与迁移

**现状（必须先知道）**：core 自有的 `quant.*` / `audit.*` / `public.stock_fundamentals` 等迁移仍是「**启动时按序执行一组幂等 DDL**」——唯一真相是 `pkg/storage/postgres.go` 的 `migrationStatements()` 数组（`migrate()` 在服务启动时逐条跑）；**没有版本表、没有 down、没有执行记录**（有意取舍，理由见 core 的 `migrations/README.md`）。`market` / `ingest` 两个 schema **不在此列**（见下一段）。`migrations/`（14 个）与 `docs/migrations/`（25 个）里的 `.sql` 是**历史镜像，不执行**——改它们不会改库。

**X1d 起（2026-10-24）**：`market` / `ingest` 两个 schema 的 DDL 归属已落到本仓 `internal/schema`（`Statements()` / `VisibleAtStatements()` / `BackfillStatements()`）。执行机制沿用 core 式 ①：有序幂等语句数组 + 启动时执行，不引入迁移库。

- **目标态（2026-11-10 已达成）**：本仓的数组是唯一真相；core 的内联数组已随 `a96d836`（2026-11-08）删除（core 只剩自己拥有的 `stock_fundamentals` / `market.index_daily` 等），双份过渡状态结束。
- **不许做的**：在本仓数组里静默 `ALTER TABLE ... SET SCHEMA`（§1 注：迁移不是改名）；也不许把 `visible_at` 直接写进 `CREATE TABLE`（列必须走独立的加列腿，否则目标侧与今天侧的列会各自长出来）。
- **X1d 物理搬迁脚本（2026-11-10）**：`migrations/0001_x1d_set_schema.sql`（另有 `.down.sql` / `.verify.sql`），单事务、幂等；目标空壳可删，**目标副本有行即报错中止**（绝不静默合并）。22 张表的清单与 `schema.TableNames()` 由 `TestMigrationTableListMatchesSchema` 钉住（三份脚本都要对得上；2026-11-12 新增的 `market.adjust_baseline_changes` 在 `public` 侧无前身，脚本对它按「不存在即 skip」处理）。它**不进** `Statements()`——迁移是运维动作，不是建表。演练（Docker PostgreSQL 16.15）：22 表搬迁、`public` 归零、探针行保留、非空冲突整体回滚（`public` 仍 22 表）、重跑 22 条 skip、`down` 还原 22 表且行数不变。**本地系统实例已执行（2026-11-10）**：系统 PostgreSQL 16.15（服务 `postgresql-x64-16`，`127.0.0.1:5432`）修复 `pg_hba.conf` 的 UTF-8 BOM 后启动；`tellurion` 库按删除前清单 DROP + 重建 → 68 条 DDL / 22 张表 → `0001` 22 条 skip → `verify.sql` 22/22 `ok`、`public_state` 全空 → 回填 12 条（空表 0 行、哨兵 12）→ 幂等复跑 + `-tags backfill` 套件全 PASS。取证见 `docs/archive/system-pg-init-2026-11-10.md`。**仍未做**：任何远端/生产实例零动作（按约定执行者是运维）。

**本仓约定**（从建仓第一天执行）：

- 迁移文件只放 `migrations/`，命名 `<序号>_<动作>.sql`，**本仓内**递增（不与别的仓共享序列，也不复用号）。
- **执行机制随第一个建表单定，二选一（不能"都不选"）**：
  1. **core 式**：Go 里的 `migrationStatements()` 数组 + 启动执行，幂等、无版本表——与 core 一致、运维零新增；
  2. **版本化**：引入迁移库 + `schema_migrations` 表（可 down、有执行记录）——服务变多后更稳，但要一次性 baseline。
  **取向**：X1~X3 期间优先 ①（少一层依赖），服务数 ≥3 或出现"必须先降级"的需求时重估 ②。
- **只前滚**：已合并的迁移不改；修错靠新增一条。
- 每条必须可重入（`IF NOT EXISTS` / `IF EXISTS`），且能在空库上一次跑完。
- 跨 schema 取数只走**只读视图或 API**；出现 `join` 别人的表就是边界腐化的第一信号。
- 结构变更的同步义务：本文件 + `docs/ARCHITECTURE.md` 的「数据归属」节必须同一次提交里更新。

## 5. 待定

- `factor_definitions`（定义）的**读方收敛**：今天 core 内部有直读，X1d 后必须只剩 API；`factor_cache` 已于 2026-11-12 删表，不再有读方收敛问题。
- `global_ohlcv` / `ohlcv_minute` 的**分区与索引**是否随迁移重做（现为内联 DDL 建表，迁移后要有可重入脚本）。
- `data_source_registry` 归 `market` 还是 `ingest`：取决于"配置算不算数据"，X1d 定。

## 6. `visible_at` 加列与历史行回填（对表 T5，2026-10-22 定）

> **状态更新（2026-10-24 / 2026-11-10）**：本节是 2026-10-22 的设计起点；门与列均已于 X1d 落地并在本机实例回填。判据与次序仍有效，"今天不存在"只描述立节时的状态。
> **要解决的矛盾**（不是"要不要做"，是"顺序错了会静默坏数据"）：`ErrVisibleAtMissing` 这道门**今天不存在**（§3 红线 2 是目标），而**已落库的行没有任何一列承载可见时刻**。门与列必须同批设计，否则门一上线就把历史数据全判违规（core 对表 §6 风险节的原话）。
> 本节只定**范围、规则、次序与判据**；执行属 X1b/X1d，DDL 文本今天仍只在 core 内联数组里（§4 已述）。

### 6.1 门的定义（执法点先钉到函数）

| 项 | 定案 |
|---|---|
| 执法位置 | `ValidatePoints`（`tellurion:pkg/data/source/etl.go:168`）——归一化之后、入库之前。它今天只判 `Symbol`/`TradeTime`/`Data` 非空，且缺项是**静默丢弃并计数**（返回 `([]UnifiedDataPoint, int)`）⇒ 加第四判据是**行为变更**：现在"少一条"进统计，改后"少可见时点"**整批拒收**。**2026-10-23 进展**：写侧门已在**数据服务侧**落地 = `tellurion-data:internal/ingest/gate.go` 的 `GatePoints`（判据 = **声明锚点列本身**非空且可解析，缺列报 `ErrVisibleAtMissing`、坏值报新哨兵 `ErrAnchorInvalid`，两者分诊；`available_date` 生成列当判据的假护栏有反证测试钉住）——core `ValidatePoints` 的第四判据随传输迁移（X1c）收编到同一处 |
| 「该批次」指什么 | 本次调用的入参切片，不是整张表。**只作用于写入路径的新批次，不追溯历史行**（历史行走 6.4） |
| 判据写法 | **「该 data_type 声明的锚点列本身非空」**，不是「有一个长得像可见时间的列非空」。差别是实打实的，见 6.3 的 `available_date` 条 |
| 读侧的另一半 | `api-schema.md` §1 注：resolve 物化时按 `visible_at <= as_of` 筛。**口径订正（本次对表逮到两处措辞）**：本仓 `docs/adr/0001` 决策 ① 写的是 `visible_at <= current_bar_time`，core 对表 L2 写的是 `visible_at <= as_of` —— 两条都不算错，但指的是**两次不同的比较**（前者在消费点逐 bar，后者在物化时给上界）。定案：**data 侧只声明并落列；比较可以发生在消费点，但任何一侧都不许重算 `visible_at`**。已 Accepted 的 ADR-0001 不原地改写，措辞合并放它的后继条目里 |

### 6.2 范围：三个集合，别一句"所有表都要加"糊过去

判据取**在册声明**（本仓 `tellurion-data:internal/ingest/declarations_*.go`，由 17 个内置 connector 的 `Declarations()` 提供：实测 **23 条声明、去重 19 个 `data_type`** = 15 个契约 wire 类型 + D-16 的 4 个前向类型（`options` / `convertible` / `futures` / `overseas`）；计数由 `internal/ingest/declaration_test.go` 的 `TestConnectors_CoverAllWireDataTypes` 钉住，声明面一变必须同批改文档——下面一律用 wire 上的**字面值**，不用 Go 标识符：`DataTypeAnnounce` 的字面值是 `announcements`、`DataTypeFundamental` 是 `fundamentals`、`DataTypeRealtime` 是 `realtime_quote`、`DataTypeMacro` 是 `macro_series`），不取 `NewTableMapper()` 的 `tables` 映射（13 张）——两者**不相等**（差 `macro_series` 与 `daily_basic`），这正是门覆盖面最容易漏的地方：

| 集 | 成员 | 处理 | 为什么 |
|---|---|---|---|
| **A · 加列**（12 张） | `ohlcv_daily_qfq`、`ohlcv_minute`、`realtime_quote`、`capital_flow`、`sectors`、`stock_sector_map`、`top_list`、`limit_up_pool`、`announcements`、`news`、`hot_search`、`global_ohlcv` | `ADD COLUMN IF NOT EXISTS visible_at TIMESTAMPTZ`（可空，先不 NOT NULL） | 经 connector→`Normalizer`→`BulkInsert` 落库，且表里**没有**语义等价的现成列 |
| **B · 不加列，承认现成列**（2 张） | `market_activity`（`daily_basic`）、`quant.macro_series`（`macro_series`） | 两表都已有 `as_of` 列，且该列就是 B 集登记的可见锚点（`internal/schema/visible_at.go:46-47`）⇒ 目标契约里它们的 `visible_at` **等于** `as_of`，再建一列 = 同表两个锚点，读方各挑一个。**理由订正（2026-12-01，W1 出口复核 5）**：原文「两条声明给的锚点都是 `as_of`」与实现不符——`macro_series` 的声明确是 `VisibleField: "as_of"`（`internal/ingest/declarations_tushare_macro.go:15`），但 `daily_basic` 的声明是 `VisibleField: "trade_date"` + `VisibleAfterClose`（`internal/ingest/declarations_tushare_daily_basic.go:9-14`，adapter 注释同述 `internal/ingest/tushare_daily_basic_adapter.go:20-25`），其可见时刻 = 交易日 15:00（contracts `market.DailyVisibleAt`），由 `as_of` 承载同一时刻。**结论不变（仍不加列）**；**待证点**：`market_activity` 今天零写者（§9.2 ⏸），`as_of` 的取值口径没有写者证据，写入腿落地时必须断言 `as_of = market.DailyVisibleAt(trade_date)`，否则「同表两个锚点」的前提不成立。原引 core `declarations.go:83` 已失效（core `pkg/data` 已迁出，2026-11-30 订正），不再作依据 | ⚠️ 但这两张表**不走 `BulkInsert`**（写腿原在 core 的 daily_basic / macro 同步腿（Migration 056 / 050），2026-11-30 订正后 `market_activity` 已零写者（§9.2 ⏸）；两条都不在 `NewTableMapper()` 的 13 个映射值里）⇒ 挂在 `ValidatePoints` 上的门**拦不到它们**。要么把它们纳入 mapper 面，要么给这两条路径各写一次执法点——**不许默认"门已覆盖全部声明源"**，这是本节最大的覆盖面限制 |
| **C · 明确在门外** | `stock_fundamentals`（见 6.3 单列）、`trading_calendar`、`stocks`、`index_constituents`、`dividends`、`splits`、因子族全部、`ingest.raw`、`sync_jobs`/`sync_schedules`/`data_migrations`、其余 `quant.*` / `research.*` | 本次不加列 | 逐个理由不同：`trading_calendar` 是 `calendar_hash` 的输入不是观测数据流；`index_constituents` 的前视风险在**成分变更时点**，归 resolve 的 `as_of` 语义（对表 D 组）；因子族的值来自计算而非 connector 声明，可见性由 `dataset_snapshot_hash` 承担。**`market.index_daily` 已不在本集合（2026-11-10）**：裁决 ⑰ 把 owner 判给 core，本仓连 DDL 与写权都不认领，登记「在门外」等于仍宣称对它有一份可见性口径 ⇒ C 集条目、DDL、`TableNames()` 条目三处同批删除 |

### 6.3 重算规则（输入 = 15 个契约 wire `data_type` 的 `TimeSemantics` + `VisibleField`；D-16 的 4 个前向类型只有声明、不落库，不参与本节回填）

| 语义 | 在册 data_type | 重算式 | 今天能不能算 |
|---|---|---|---|
| `after_close` | `ohlcv_daily`、`capital_flow`、`top_list`、`limit_up_pool`、`daily_basic`、`global_ohlcv` | `visible_at = trade_date 的 15:00 北京时间` = 该日 **UTC 07:00**（若图省事按"该日 UTC 零点"落，等于北京 08:00，比收盘**早 7 小时** = 前视方向） | 能算，但 `global_ohlcv` 是**境外市场**（yahoo / alpha_vantage），"15:00 北京"对它不成立而源不给市场时区 ⇒ 它走 6.4 第一档，**不许按 A 股收盘时刻套** |
| `announcement_day` | `fundamentals`、`announcements`、`macro_series` | `visible_at = 锚点列当日 00:00 北京时间`（锚点分别是 `ann_date` / `ann_time` / `as_of`；`ann_time` 带时刻时**直接用时刻**，别再折成零点） | 能算，**前提是锚点列非空**。⚠️ 粒度代价要写明：这条语义本身是**日粒度**（词表注释原话「披露日早于等于回测日期才可用」），折成当日 00:00 等于宣布「披露日凌晨即可见」，而 A 股公告**多在盘后**发布 ⇒ 相对真实可见时刻最多早一整天。**这是 `announcement_day` 自带的口径，不是本节新增的风险**；日频研究踩不到，盘中 / 分钟策略会踩到。要压实时刻属于**枚举扩展**（如加 `announcement_after_close`）= MINOR + 「常量 + 校验 + SPEC」三件套同步，**不许在重算式里偷偷加偏移**（那等于改语义却不改词表） |
| `custom` | `realtime_quote`、`ohlcv_minute`、`sectors`、`stock_sector`、`hot_search`、`news` | 按声明的 `VisibleExpr` | ⚠️ **今天落不了地**：6 条 custom 的 `VisibleExpr` 全是中文自然语言（`"visible_at = fetch_time（实时快照，观察时刻即可见）"` `:96`、`"visible_at = bar_period_end（分钟 bar 周期结束即可见）"` `:104`），`validateDeclarations` 只判非空、不解析。两条出路：X1a 把它**结构化**（`{kind: period_end, offset: freq}` 一类），或由实现侧"看懂中文"各写一段 SQL —— 后者就是把协议语义放回注释，禁。本次定案：`fetch_time` 一族（`realtime_quote` / `sectors` / `stock_sector` / `hot_search`）按语义**等于 `ingest_time` 列**，直接取；`ohlcv_minute` 的 `bar_period_end` 算不了（要频率 + 周期长度），走 6.4；`news` 的锚点是实列 `publish_time`，直接算 |
| `next_open` | **零声明** | 词表里有（`tellurion:pkg/domain/market/visibility.go:72`），15 个契约 wire `data_type`（加 D-16 的 4 个前向类型共 19 个在册值）里没有一个用它 | 无历史行需回填。规则留空**但不许删枚举值**——删取值是 breaking |

> **`stock_fundamentals` 单列一条（本节最容易做成假护栏的地方）**：这张表**已经有**一列形状完全相同的生成列——
> `ALTER TABLE stock_fundamentals ADD COLUMN IF NOT EXISTS available_date DATE GENERATED ALWAYS AS (COALESCE(ann_date, trade_date)) STORED`（`tellurion:pkg/storage/postgres.go:476`，Migration 031，`postgres.go:456` 那行注释自己标的是 **P1-4 / 语义债**）。
> 更值得留意的是它的设计理由原文（`postgres.go:470-471`）：「生成列从物理上保证：**它不可能为空**，也不可能和 COALESCE 的结果不一致，加列时存量自动算好（不需要回填 UPDATE）」——这句在"防丢列"上是优点，**搬到可见性门上就是缺陷本身**。
> 两条后果：① **别再新建 `visible_at`**——同表两个可见性锚点必然漂，且今天所有 PIT 读都走 `available_date`（`pkg/storage/fundamentals.go:69`、`:121`、`:165`）；
> ② **门在这张表上用 `available_date` 判就是假护栏**：`trade_date NOT NULL` + COALESCE ⇒ `available_date` **永远非 NULL**，「`visible_at IS NOT NULL` 才放行」恒真，`ann_date` 缺失（= 真实披露日未知、退化成报告期截止日 = 前视）的行照样大摇大摆进门。
> 所以执法判据必须是 **`ann_date IS NOT NULL`**，不是 `available_date IS NOT NULL`。
> COALESCE 这条兜底本身要不要改（改成 `ann_date` 为空即 NULL），是个有代价的岔路：改了更诚实，但**今天能读到的那批 ann_date 为空的行会全部消失**，`GetFundamentalsPIT` 的结果集会变小 —— 属 X1d 裁决，本节不默默改，只把"不许拿生成列当判据"钉成 6.6 的验收②。

### 6.4 算不了的处理（三档，禁止第四档）

按可用性递降；**每档的代价都要写进行为说明**，否则下一位执行者会以为兜底是免费的：

1. **保守兜底 `visible_at = ingest_time`**（A 集 12 张里 11 张有这列）——语义 = 「至少在导入时才可能到手」，与宏观 `as_of` 的既有裁决同形（立节时 core 的 `declarations.go:60-77`，代价「失去发布日精度」2026-10-16 已由用户接受）。**这条不是无损兜底**：该行在此时刻**之前**的任何 `as_of` 都取不到 ⇒ 用它跑历史回测是**系统性少数据**，不是"精度差一点"。
2. **拿不到 `ingest_time` 的**：A 集里唯一一张是 `ohlcv_daily_qfq`（DDL 只有 `created_at`，`NewTableMapper()` 给它的列集合也不写 `source`/`ingest_time`）⇒ 用 `created_at` 顶第一档；`stock_fundamentals` 同理被禁止写那两列（`bulk_insert_fundamentals_pit_test.go:157` 的 forbidden 名单点名 `source`/`ingest_time`/`available_date`/`created_at`），但它在 6.3 单列那条里已定：**判据走 `ann_date`，不新建列**。用 `created_at` 时要在列注释里写明「本列是 UTC 入库时刻的代理，不是源披露/收盘时刻」。
3. **三档都拿不到 ⇒ `visible_at` 留 NULL**，读路径必须显式排除（`WHERE visible_at IS NOT NULL AND visible_at <= $as_of`）。**不补零、不猜、不回填 `trade_date`**。
4. **禁止的第四档**：`UPDATE ... SET visible_at = trade_date` 一把梭让门变绿。这正是 `available_date` 的 COALESCE 已经犯过的形状（把"我不知道"写成"报告期截止日就能看"），§3 红线 3 就是为它写的。

### 6.5 上线次序（四步；顺序红线在最后一行）

| 步 | 动作 | 机制 |
|---|---|---|
| D1 | 加列（可空 `TIMESTAMPTZ`，不 NOT NULL、不设默认） | ✅ **已落本仓**（2026-10-24，X1d）：`internal/schema.VisibleAtStatements()`，A 集 12 张各两条（`market.*` 目标 + `public.*` 今天） |
| D2 | 分批回填（按 6.3 规则 + 6.4 档位） | 一次性重活**必须靠哨兵防重放**：`data_migrations`（`postgres.go:492`，`name TEXT PRIMARY KEY, applied_at TIMESTAMPTZ DEFAULT NOW()`）+ `IF NOT EXISTS (SELECT 1 FROM data_migrations WHERE name='...')`，形状照 Migration 052 / 054（`:521`、`:555`）。DBT-07 的实测教训就记在 §4：哨兵置位后**不可重放**，且默认构建的测试曾把 054 的整表 ×1000 真的作用在 3,926,510 行上 ⇒ 回填腿只允许出现在启动路径或 tagged 集成套件，不许进默认 `go test`（护栏：core `internal/repoguard/store_migration_isolation_test.go`）。**2026-10-24 ✅ 仅测试库已执行**：`internal/schema/backfill_pg_test.go`（`go test -tags backfill ./internal/schema`，默认构建不编译；DSN 只认 `DATA_TEST_DSN` 且库名须 `_test`，生产 DSN 自动 skip）在临时 schema 里真跑 `BackfillStatements()`；**生产库未回填** |
| D3 | 开门：`ValidatePoints` 加第四判据（只拦新批次） | ✅ **已落本仓**（2026-10-24，X1d 写面），**两道防线**：① `internal/ingest.GatePoints` 按该 data_type 的**声明锚点**逐点校验（缺 ⇒ `ErrVisibleAtMissing`、坏值 ⇒ `ErrAnchorInvalid`），失败**不触达 store**；② `internal/store.BulkInsert` 在开事务前再判一次 `Point.VisibleAt`，任一点为零 ⇒ 整批拒收（防御直达 store 的调用）。core `ValidatePoints` 的第四判据随传输迁移收编；与 `ErrVisibleAtMissing` 的新建同一条 commit（对表 E 组：哨兵只增不删不改语义） |
| D4 | 读路径切到 `visible_at` | 逐表切；每张表切之前先跑对照腿 |

**回填前先数行**：逐表 `SELECT count(*) FROM <t> WHERE <锚点列> IS NULL` 登记，再决定分批大小——本文件**不写行数**（没实测就不写）。
**每批要对拍**：回填前后 `count(*)` / `min(visible_at)` / `max(visible_at)` 三项不变式 + 一条现成 PIT 读函数的结果不变（`GetFundamentalsPIT`，`pkg/storage/fundamentals.go:114` 就是对照腿）。
**两条顺序红线**：① D3 必须在 D2 之后（否则门一开就把历史全判违规）；② **D2 未完成期间，读路径不许开始按 `visible_at` 过滤** —— 未回填的行会凭空消失，那是**反方向**的静默数据缺失，和泄漏一样不会报错。

### 6.6 验收（可机械执行）

1. A 集 12 张表都有 `visible_at` 列且可空；B 集 2 张表的 `as_of` 在文档与协议里被**明确承认为** `visible_at`（不是"看起来像"）。
2. 造一条 `ann_date` 为 NULL 的财报行走 `BulkInsert` ⇒ **拒收**，错误报文点名 `ann_date`。破坏验证的**第二条腿**：把执法判据换成 `available_date IS NOT NULL` 之后，这条测试**必须仍然红**——它若变绿，说明判据被偷换成了那个永不为 NULL 的生成列，即 6.3 点名的假护栏，本节作废。⚠️ **现状（2026-10-24）**：`fundamentals` 属 C 集，写面在 `specFor` 处以 `ErrWriteTableNotInASet` 拒写（早于锚点校验）⇒ 这条判据的落点是 fundamentals 自己的同步腿，**不在 `BulkInsert` 上**；不许用「写面拒了」冒充「锚点判据已生效」。写面的覆盖面由 A 集 spec 复核（`TestWriteSpecs_MatchASetAndConnectorTypes`）与 B 集拒写用例（`TestWriter_RejectsTablesOutsideASet`）钉住。
3. 覆盖面要如实登记：B 集与 C 集里「门拦不到」的每一条，都要有一条测试或一条显式豁免，**不许靠"门在 ETL 上"这句话默认全覆盖**。
4. **已落的测试证据（2026-10-24，G4）**：整批拒收 —— `TestWriter_RejectsWholeBatchWithoutVisibleAt`、`TestETLProcess_MissingVisibleAnchorRejectsWholeBatchWithoutWriting`、PG 腿 `TestPG_BulkInsert_RejectsBatchWithoutVisibleAt`；B 集拒写 —— `TestWriter_RejectsTablesOutsideASet`、PG 腿 `TestPG_BulkInsert_RejectsBSetType`；同 hash 重写 —— `TestWriter_SameContentRewriteIsNoOp` / `TestPG_BulkInsert_IsIdempotentOnSameContent`，异内容 —— `TestWriter_DifferentContentFailsLoudAndRollsBack` / `TestPG_BulkInsert_ConflictingContentRollsBackWholeBatch`。**破坏验证**：把 `store.BulkInsert` 的 `VisibleAt` 判空短路（`if false && …`）⇒ 整批拒收用例红；逐字节还原后绿（SHA256 一致）。
5. **回填测试证据（2026-10-24，P6，仅测试库）**：`TestBackfillSuite_TestDatabaseOnly`（`-tags backfill`）PASS —— A 集 12 张回填后无 NULL 且逐档取值符合 §6.3/§6.4（after_close 显式 15:00 北京、锚点列、`ingest_time`、`created_at`），哨兵逐条对账且二次执行不改值，B 集 `as_of` 不改写、C 集无 `visible_at`；临时 schema 跑完即删。**生产 DSN 自动 skip**由 `TestBackfillTestDSN_ProductionDatabaseIsSkippedNotRun` 钉住（只读 `DATA_TEST_DSN`，库名须 `_test`）。**破坏验证**：`057a` 改成 `SET visible_at = trade_date` ⇒ 禁止第四档用例 + 测试库取值/零点两条断言红；逐字节还原后绿（SHA256 一致）。
6. **写面经 HTTP 的覆盖面（2026-10-25，H4 ②）**：`POST /ingest/points` 的 A 集门与 `ON CONFLICT DO NOTHING` 语句形状由 `internal/httpapi/points_test.go:TestIngestPointsThroughRealWriter` 在**真 `store.Writer`** 上钉住（B 集 `daily_basic` / C 集 `fundamentals` 过闸门后仍被写面拒收，且一条 INSERT 都没发出；A 集 `ohlcv_daily` 发出的 SQL 含 `visible_at` 列）。「缺 `visible_at` 整批不落」在装配层另有一条独立腿（`internal/assembly`：`TestWriteRejectsWholeBatchWithoutAnchorAndNeverCallsStore`）。⚠️ **诚实边界（2026-11-10 更新）**：上述单测不连库；真 SQL 腿由 `internal/store` 的 `DATABASE_URL`-gated PG 套件覆盖，写端点已于 2026-11-07 晚在真 PG（便携 16.2）上端到端跑过（同内容 200 / 改内容 409 / 停库 503），见 `api-schema.md` §1 注。

### 6.7 V2.0 双时点与读面 PIT 闸门（2026-12-01，I-V23.P1 / I-V30.P1 / I-V30.P2）

> 依据：`tellurion-docs:docs/design/v2-0-implementation-design.md` §1 的 V-23 / V-30，ADR-049 D1/D4。
> 本节只补**已落地**的形状与执法点，不改 6.3 的锚点重算式。

| 项 | 落地 |
|---|---|
| 双时点类型 | `internal/schema/visible_at.go`：`DualTime{EventTime, KnowledgeTime}`。`KnowledgeTime` **就是 `visible_at` 列**（不另建列，同表两个锚点必漂）；`EventTime` 是事实发生时间（`trade_date` / `ts` / `ann_time` / 观测期），**只携带、不参与可见性判定** |
| 缺可知时间 | `NewDualTime` 缺 `knowledge_time` ⇒ `ErrKnowledgeTimeMissing`；零值 `DualTime.Usable()==false`。**未声明的可见性不是「永远可见」**，一律 fail-closed |
| 唯一谓词 | `schema.KnowledgeTimeVisibleAsOf(knowledge, asOf)`：`knowledge_time <= as_of`，瞬间比较（带任意 Location 与 UTC 等价）。`normalize.VisibleAsOf`、store 闸门、`serving` 导出校验三处都收敛到它；`schema_test.go:TestPITSemantics` 用真值表与 contracts `market.OHLCV.VisibleBy` 逐点对账，contracts 漂移即红 |
| 读面闸门 | `internal/store/availability.go`：`PITGate(bars, asOf)` + `Store.ReadBarsAsOf(...)`（ADR-049 D1：过滤在 data 读面，不在 core）。零 `as_of` ⇒ `ErrPITAsOfRequired` 且**不发查询**（不读墙钟）；未来行计 `DroppedFuture`、缺时刻行计 `DroppedUnknown`，`Visible+Dropped == 入参行数`，**静默丢行不允许** |
| 判据 | `go test ./internal/schema -run TestVisibleAt`（E-V23-3）、`go test ./internal/schema -run TestPITSemantics`（E-V30-3）、`go test ./internal/store -run TestPITGate`（E-V30-3）；破坏验证留痕 `reports/v2/E-V23-3/mutation.log`、`reports/v2/E-V30-3/mutation.log` |
| 仍是兼容读面 | `Store.ReadBars` 不带 as_of（G3 只读兼容端点用），文档与代码注释同注明「不做 PIT 过滤」；需要 PIT 的调用方**只能**走 `ReadBarsAsOf` |


## 7. K3 十张「有表无写者」的处置（SVC-DATA-G2 ③③，2026-11-07）

> **问题来源**：材料 `tellurion:docs/design/qt-decoupling/core-governance-decision-materials-2026-10-26.md` §5.2 K3 列出本仓 DDL 里 **10 张表在今天没有任何本仓写者**（market 侧 7 + ingest 侧 3）。
> **取证方法**：在 core 仓 `pkg/storage/*.go` 逐文件 `git grep` 字面写点（`INSERT INTO` / `UPDATE` / `DELETE FROM`），并单独核对 `BulkInsert` 的动态拼表名路径——`tellurion:pkg/storage/bulk_insert.go:44-58` 的 `NewTableMapper()` 只映射 13 个 `data_type`，`:331` 用映射结果拼 `INSERT INTO %s`；**这 10 张均不在映射里**，所以不是「BulkInsert 漏传」，而是「本仓今天确实没有写者」。
> **结论分布**：9 张「补写者」+ 1 张显式声明「只由 core 写，本仓不拥有」+ 0 张弃表。**今天本仓对这 10 张的写者数 = 0**（本仓 `.go` 里只有 DDL，没有指向它们的 `INSERT` / `UPDATE` / `DELETE`）；补写者落地前，core 的写点仍是已登记的过渡写者，归零在 `tellurion:SVC-CORE-DATA-RETIRE`。

| 表 | 今天的写者（core 取证） | 处置 | 说明 |
|---|---|---|---|
| `stocks` | `tellurion:pkg/storage/stocks.go:29`（`SaveStock`）、`:61`（`SaveStockBatch`） | **补写者** | 标的基础数据，随 stock 同步腿收编进本仓；core 写点是过渡，不新开第二套语义 |
| `dividends` | `tellurion:pkg/storage/cache.go:280`（`SaveDividendBatch`） | **补写者** | 公司行为，属行情参考数据；同 `stock` 同步腿 |
| `splits` | `tellurion:pkg/storage/cache.go:499`（`SaveSplitBatch`） | **补写者** | 同上 |
| `trading_calendar` | `tellurion:pkg/storage/calendar.go:21`（`SaveTradingCalendarEntry`）、`:43`（`SaveTradingCalendarBatch`） | **补写者** | 按 §6.2 属 C 集：它是 `calendar_hash` 的输入、不是观测流，**不补 `visible_at`**；补写者不等于加列 |
| `index_constituents` | ~~`tellurion:pkg/storage/cache.go:383`（`SaveIndexConstituentBatch`）~~ | ✅ **已接管（2026-11-12，DATA-INDEX-CONSTITUENTS；2026-11-30 补历史区间，`DATA-INDEX-CONSTITUENTS-HISTORY`）** | 写者 = `store.ReferenceWriter.AdvanceIndexConstituents`（作业 `index_constituents`，最新一期快照增量推进）+ `ReplaceIndexConstituentHistory`（作业 `index_constituents_history`，多期快照差分后整段替换）；口径与 PIT 边界见 §9.6 |
| `market.index_daily` | `tellurion:pkg/storage/index_daily.go:31`（`saveIndexDailySQL`） | **显式声明「只由 core 写，本仓不拥有」** | 裁决 ⑰ 明定归 core（`tellurion:docs/design/qt-decoupling/cross-repo-decision-record-2026-10-25.md` ⑰）。**2026-11-10 已施工**：本仓 DDL、`TableNames()` 条目、C 集豁免三处删除，并加守卫 `TestIndexDaily_IsNotOwnedByThisRepo`（本仓 statements 出现该表即红）——从「建表但不认领写权」收紧为「连表都不建」，因为两套 DDL 形状不同、先建表者定形 |
| `market_activity` | `tellurion:pkg/storage/market_activity.go:35`（`saveMarketActivitySQL`） | **补写者** | B 集：写者是 core 的 `daily_basic` 同步腿（不经 `BulkInsert`）；收编那条腿时由本仓补写者接管 |
| `ingest.raw` | ~~`tellurion:pkg/storage/ingest_raw.go:62`（`SaveRawIngest`）~~ **文件已删（`a96d836`，2026-11-08）** | ✅ **已接管（2026-11-12，ADR-0010）** | 本仓 `store.EvidenceStore` 独占写读（`POST /api/ingest/raw` / `GET /api/evidence[/{content_hash}]`）；落库前脱敏、保留期清理见 §9.5；core 只做读反代 |
| `sync_jobs` | ~~`tellurion:pkg/storage/sync_jobs.go:15`（`CreateSyncJob`）、`:107`（`UpdateSyncJobIfStatus`）、`:173`（`DeleteSyncJob`）~~ **文件已删（`a96d836`，2026-11-08）** | ✅ **已接管（2026-11-10，X1c）** | 本仓 `internal/sync.NewPGStore` 独占读写（`FOR UPDATE SKIP LOCKED` 领取、`FinishJob` 写终态）；`/api/sync/jobs*` 是唯一入口 |
| `sync_schedules` | ~~`tellurion:pkg/storage/sync_jobs.go:230`（`CreateSyncSchedule`）、`:326`（`UpdateSyncSchedule`）、`:346`（`DeleteSyncSchedule`）~~ **文件已删（`a96d836`，2026-11-08）** | ✅ **已接管（2026-11-10，X1c）** | 本仓 `internal/sync` 的 Scheduler（30s 扫 due + `EnqueueFromSchedule` 单事务入队并推进 `next_run_at`） |

> **未取证项**：本表只钉「core 有字面写点」与「本仓无写者」两件事；**各写点在运行期是否仍被调用**（例如某个 executor 已被 feature flag 关掉）不在本单取证范围，写「未取证」，不把「有字面 SQL」冒充「线上仍在写」。
> **订正（2026-11-30）**：上表三行的 core 写点已随 `SVC-CORE-DATA-RETIRE` **删除**，不再是「过渡写者」——`tellurion:pkg/storage/cache.go` 已无 `SaveDividendBatch` / `SaveSplitBatch`（0 命中），`tellurion:pkg/storage/market_activity.go` 文件已不存在（`Test-Path` = false）。因此 `dividends` / `splits` / `market_activity` 今天在**全仓**都是零写者（不是「等收编过渡写者」），处置与 §9.2 的 ⏸ 挂起一致；`stocks` / `trading_calendar` 两行的 core 写点仍在，未变。
> **护栏关系**：`internal/repoguard` 只约束**写语句的 schema**（本仓只许 `market.` / `ingest.` / `pg_catalog` / `information_schema` / 临时表），**不约束表覆盖**——K3 的 10 张属于「写者缺口」，不是「越界写」，两者不能互相冒名。

## 8. `DATA_MARKET_SCHEMA` 口径与物理搬迁前置（SVC-DATA-G2 ③④，2026-11-07）

**三句话钉死口径**：

1. **出厂值是 `market`**：`deploy/compose.yaml` 的 `DATA_MARKET_SCHEMA: market`；`cmd/dataservice/main.go` 只把它交给 `store.Options.MarketSchema`。
2. **它只决定本仓 SQL 的表名前缀，不决定 DDL 落点**：`applySchema` 固定执行 `schema.Statements()`，`market` / `ingest` 是 DDL 里的字面量；空值在 `internal/store` 的标识符拼装处回落为 `public`（注释写明是兼容 D4 之前的过渡值）。
3. ~~core 用裸表名写、core 仓内没有 `search_path` ⇒ 落 `public.*`~~ **（2026-11-08 起不再成立）**：core 的数据面写点已随 `a96d836` 全部删除；本机实例 2026-11-10 已执行 `SET SCHEMA`，`public` 侧 22 张同名表归零。今天 `DATA_MARKET_SCHEMA=market` 与 core 之间只剩 `market.index_daily`（裁决 ⑰：core 自带 schema 前缀，DDL 也在 core，本仓不建不读）。`ingest.raw` 在 core 侧零写点，本仓的归档面于 2026-11-12 落地（ADR-0010，见 §9.5）。

**物理 `SET SCHEMA` 搬迁的前置 = core 停写**（不是「本仓 DDL 先建好」）：

> **2026-11-10 状态**：前置已满足（core 写点归零），搬迁已在本机实例执行；下面三条保留为可复用的搬迁纪律，不再代表待办。

- 只要 core 还在用裸表名写，把 `public.x` 搬进 `market.x` 之后，core 的下一次启动迁移/写入会再次解析到 `public.x`（或再次 `CREATE TABLE IF NOT EXISTS x`），结果不是报错就是**悄悄长出第二份同名表**——两种都与「单一 writer」相反。
- 因此搬迁顺序只能是：**core 写点归零/删除 → 确认无裸名写 → 再 `SET SCHEMA`**。core 侧那一半是 `tellurion:SVC-CORE-DATA-RETIRE`（本仓不改 core 写点，见 G2 ④）。
- `DATA_MARKET_SCHEMA` 在代码里保留「空 = public」只是兼容保留；**它不是搬迁开关**：切这个变量不搬任何一行数据，也不改变 DDL 落点。出厂 compose 始终写 `market`，运维不要用改环境变量来代替 `SET SCHEMA`。

## 9. 逐表 writer / reader 清单（SVC-DATA-G3 ③，2026-11-10）

> **表名口径** = `internal/schema.TableNames()` 的 **34 张**（`market` 30 + `ingest` 4）。
> **取证方式**：本仓写者/读方逐条点名 `internal/store`、`internal/sync`、`internal/schema` 的 SQL 常量与端口实现；core 侧实测
> `git grep -nE '(INSERT INTO|UPDATE|DELETE FROM|TRUNCATE)[[:space:]]+(market|ingest)\.' -- '*.go' ':!*_test.go'` ⇒ 唯一命中 `pkg/storage/index_daily.go:31`（`market.index_daily`，**不属本仓 34 张**）。
> core `cmd/data` / `pkg/data` 已于 `a96d836`（2026-11-08）整体删除；`Test-Path cmd/data` / `Test-Path pkg/data` 均为 False。

### 9.1 有本仓写者的表（22 张）

| 表 | 本仓写者 | 本仓读方 |
|---|---|---|
| `market.ohlcv_daily_qfq` | `store.Writer.BulkInsert`（`POST /ingest/points`；同步作业 worker 同一写面；`extra.overwrite=true` 时走 UPSERT，ADR-0011） | `GET /ohlcv/{symbol}`、`POST /api/v1/ohlcv/bulk`、`GET /datasets/resolve`（`store.ReadBars`）、`GET /datasets/{hash}`（`store.DataVersion`） |
| `market.adjust_baseline_changes` | `store.AdjustBaselineStore.Save`（唯一调用方是 `tushare.Client` 的基准解析：bootstrap / manual；append-only，bootstrap 每 symbol 唯一） | `store.AdjustBaselineStore.Load` / `LatestTradeDate`（日线取数在算 qfq 前读当前基准）；运维可按 `symbol, changed_at` 直查变更历史 |
| `market.ohlcv_minute` | 同上 | `GET /datasets/resolve`（`1m`，`ReadBars`）、`GET /datasets/{hash}`（`DataVersion`）；**无**逐分钟兼容端点 |
| `market.realtime_quote` | 同上 | 无 |
| `market.capital_flow` | 同上（东财 connector / `POST /ingest/points` 投点） | 无 |
| `market.sectors` | 同上 | 无 |
| `market.stock_sector_map` | 同上 | 无 |
| `market.top_list` | 同上 | 无 |
| `market.limit_up_pool` | 同上 | 无 |
| `market.announcements` | 同上 | 无 |
| `market.news` | 同上 | 无 |
| `market.hot_search` | 同上 | 无 |
| `market.global_ohlcv` | 同上 | 无 |
| `market.stocks` | `store.ReferenceWriter.UpsertStocks`（作业类型 `stocks`，`ON CONFLICT (symbol)` upsert；**旁路点位闸门**；解析契约由 fixture 钉住，缺 `delist_date` 即拒写；含 `delist_date`，见 ADR-0009 决策二） | `GET /stocks`、`GET /api/v1/stocks/{symbol}`、`GET /api/v1/stocks/listing-windows`（上市/退市窗口，2026-11-12） |
| `market.trading_calendar` | `store.ReferenceWriter.UpsertTradingDays`（作业类型 `trading_calendar`，`ON CONFLICT (trade_date)` upsert；缺 `is_open` 即拒写；**单交易日历**，混交易所批次拒写，`exchange` 仅 provenance，见 ADR-0009） | `GET /api/v1/trading/calendar` |
| `market.index_constituents` | `store.ReferenceWriter.AdvanceIndexConstituents`（作业 `index_constituents`，最新一期增量推进）+ `ReplaceIndexConstituentHistory`（作业 `index_constituents_history`，多期差分后整段替换；口径见 §9.6） | `GET /index/{code}/constituents`（默认按时点、`?history=1` 全区间）、`GET /datasets/resolve` 的 universe 判定（`pit_eligible` 按覆盖区间自报） |
| `market.stock_fundamentals` | `store.ReferenceWriter.UpsertFundamentals`（作业类型 `fundamentals`；取 Tushare `fina_indicator` 按**报告期**区间拉全，`ON CONFLICT (ts_code, trade_date)` upsert，后到者覆盖非 NULL 列；`available_date` 是生成列 `COALESCE(ann_date, trade_date)`，PIT 判据靠它，见 ADR-0012） | 本仓暂无读端点；待 core 把 `GetFundamentalsPIT*` 从 `public` 切到 `market`（2026-11-12 只报不改） |
| `market.daily_basic` | `store.ReferenceWriter.UpsertDailyBasic`（作业类型 `daily_basic`；取 Tushare `daily_basic` 按**交易日**区间逐票拉回，`ON CONFLICT (ts_code, trade_date)` upsert，后到者覆盖非 NULL 列；缺失字段落 NULL 不折 0；PIT 判据是 `trade_date`，见 ADR-0012 追加节） | 本仓暂无读端点；待 core 的 `value` 维度改读它（按 `trade_date` 对齐，`pe_ttm` 优先，2026-11-12 只报不改） |
| `ingest.sync_jobs` | `internal/sync`（`PGStore`，11 条作业/排程端点） | 同左（`GET /api/sync/jobs*`） |
| `ingest.sync_schedules` | 同上 | 同上 |
| `ingest.raw` | `store.EvidenceStore.Put`（`POST /api/ingest/raw`；单写者 = 本仓；`ON CONFLICT (content_hash) DO NOTHING`，冲突内容比对） | `GET /api/evidence/{content_hash}`、`GET /api/evidence`；保留期清理 `PurgeExpired`（§9.5） |
| `market.universe_specs` | `store.UniverseSpecStore.Register`（`POST /internal/research/universes`；**只插不改**：同身份异内容 409、同 hash 异身份 409、同身份同 hash 幂等） | `store.UniverseSpecStore.Get`（`GET /internal/research/universes/{id}/{version}`）、`POST .../resolve`（按 `as_of` 解析成员；缺 listing 数据标 `unavailable`，不默认放行） |

> 参考数据的解析契约（`stock_basic` / `trade_cal` 字段形状、缺列 fail-closed）由 `internal/sync/reference_contract_test.go` + `testdata/*.json` 钉住；2026-11-11 已用 `TUSHARE_TOKEN` 线上核对（L 5580 行 / D 343 行 / `trade_cal` 4 列），**未**走过生产部署后的作业级写入。

### 9.2 零写者的表（3 张存量 + 3 张合约模型表 + 4 张宽度补项表 + 1 张隔夜指标表 + 1 张哨兵；均为「挂起」，见 ADR-0008 / ADR-050 / D-15 / D-20）

| 表 | 本仓写者 | 本仓读方 | 处置（2026-11-12） |
|---|---|---|---|
| `market.dividends` | 无 | 无 | ⏸ 挂起：无消费者、无 connector。重开 = 公司行为/复权消费方出现 |
| `market.splits` | 无 | 无 | ⏸ 挂起：同上 |
| `market.market_activity` | 无 | 无 | ⏸ 挂起：B 集（`as_of` 语义）；`daily_basic` 传输可取数但写面被 `writeExcludedTypes` 排除，补 B 集写者属另一设计。重开 = B 集读消费者出现 |
| `market.contracts` | 无 | 无 | ⏸ 挂起（2026-12-01，ADR-050 / D-14 只落模型与 DDL；D-16 只落四类新资产声明与缺主数据拒收）。重开 = 合约主数据写面开工 |
| `market.term_structure_points` | 无 | 无 | ⏸ 挂起：同上。重开 = 期限结构取数腿开工 |
| `market.clause_states` | 无 | 无 | ⏸ 挂起：同上。重开 = D-19 治理事件源开工（条款证据链） |
| `market.margin_trading` | 无 | 无 | ⏸ 挂起（2026-12-01，D-15 只落表列与声明字段，见 §1.7）。重开 = 两融取数与写面开工 |
| `market.share_unlock` | 无 | 无 | ⏸ 挂起：同上。重开 = 解禁取数与写面开工（可见性走 `ann_date`） |
| `market.share_pledge` | 无 | 无 | ⏸ 挂起：同上。重开 = 质押取数与写面开工 |
| `market.etf_shares` | 无 | 无 | ⏸ 挂起：同上。重开 = ETF 份额取数与写面开工 |
| `market.overnight_indicators` | 无 | 无 | ⏸ 挂起（2026-12-01，D-20 只落表与可见性口径，见 §1.8）。重开 = 隔夜指标取数与写面开工 |
| `ingest.data_migrations` | 仅 `schema.BackfillStatements()` 哨兵（`-tags backfill`，运维执行） | 回填 guard | 不是日常写者，不计入上表 |

> `market.index_constituents` 已于 2026-11-12 移出本表（重开 `DATA-INDEX-CONSTITUENTS`；2026-11-30 起写者为 `AdvanceIndexConstituents` + `ReplaceIndexConstituentHistory`，见 §9.1 与 §9.6）。
> `ingest.raw` 已移出本表：2026-11-12 起由本仓证据归档面接管（ADR-0010，见 §9.1 与 §9.5）。

### 9.3 与本仓相关但不属 33 张的一张表

| 表 | 归属 | 写者 | 本仓读方 |
|---|---|---|---|
| `market.index_daily` | **core**（DDL 与读写都在 core，裁决 ⑰） | core `pkg/storage/index_daily.go:31` | 无（本仓不建、不读） |

> **`stock_fundamentals` 已移出本节（2026-11-12，ADR-0012）**：写点原先随 core `pkg/data` 退役归零、`public.stock_fundamentals` 实测 0 行。现在**写点 = 本仓 `market.stock_fundamentals`**（§9.1），`public` 旧表只待 core 改读后退役。此前「DDL 与写点都在 core」的结论已过期。

### 9.4 结论

- **G3 ①「唯一 writer 变成本仓」成立**：core 非测试代码对 `market.*` / `ingest.*` 的写点 = 0（唯一例外是裁决 ⑰ 显式留给 core 的 `market.index_daily`）。
- **零写者已从 7 张降到 3 张**：`stocks` / `trading_calendar` 补了参考数据写者（ADR-0008），`ingest.raw` 由证据归档面接管（ADR-0010），`index_constituents` 由指数成分腿接管（2026-11-12，§9.6）；剩余 `dividends` / `splits` / `market_activity` 登记为 **⏸ 挂起**（各带重开条件，不计开放项），不再有「无归属」的零写者。2026-12-01 起 `contracts` / `term_structure_points` / `clause_states` 三张 ADR-050 模型表同样是 **⏸ 挂起**（D-14 只落模型与 DDL，写面归 D-16/D-19）；同日 D-15 的四张宽度补项表（`margin_trading` / `share_unlock` / `share_pledge` / `etf_shares`）也只落表列与声明字段，同样 **⏸ 挂起**（取数与写面另单）。
- **读方覆盖**：9 张业务表 + 2 张作业表有本仓读端点（`ohlcv_daily_qfq` / `ohlcv_minute` / `stocks` / `trading_calendar` / `index_constituents` / `ingest.raw` / `sync_jobs` / `sync_schedules`）；其余 15 张中 11 张只写不读、3 张挂起零写零读、1 张回填哨兵；新增的 `market.stock_fundamentals` 与 `market.daily_basic` 也**只写不读**（core 切读前，2026-11-12，ADR-0012）。
- **X1d 物理 `SET SCHEMA` + `visible_at` 回填已在本机实例执行（2026-11-10）**：X1d 当时搬迁 22 张目标表；此后新增 11 张（3 张参考/估值表 + 3 张 ADR-050 合约模型表 + 4 张 D-15 宽度补项表 + 1 张 D-20 隔夜指标表，以 §1 表清单为准），当前 `TableNames()` 为 **33 张**（4 `ingest` + 29 `market`），`public` 归 0、A 集 NULL 归 0、哨兵 12、幂等复跑通过（`docs/archive/x1d-local-replay-2026-11-10.md`）；未接触远端/生产库。

### 9.5 `ingest.raw` 证据归档面口径（2026-11-12，ADR-0010）

**归属与写者**：`ingest.raw` 的唯一写者是 data 服务（`store.EvidenceStore.Put`，入口 `POST /api/ingest/raw`）。core 只保留 `GET /api/evidence/{content_hash}` 读反代，**不持有第二份证据存储**；出现第二个写者 = 边界已腐化（§1.5 红线）。

**表结构与索引**：DDL 在 `internal/schema/ingest.go`（`content_hash` 主键）；读面按 `fetched_at DESC, content_hash DESC` 排序，2026-11-12 补索引 `idx_ingest_raw_fetched_at (fetched_at DESC)`，与保留期清理共用。

**内容哈希（内容寻址）**：`content_hash` = **脱敏后** payload 的规范化 JSON 的 sha256（小写 hex，64 位）。规范化 = `json.Decoder.UseNumber` 解码 → `json.Marshal`（map 键字典序）。先脱敏再哈希，保证引用方拿到的哈希能读回同一条记录。同 hash 重复写为 no-op；同 hash 异内容 → 500，不覆盖。

**落库前脱敏**：递归遍历 payload；键名归一（小写、去掉 `-` 与 `_`）后命中下列集合的值替换为 `"[REDACTED]"`（数组/嵌套对象递归，非字符串值同样替换）：

```
token, accesstoken, refreshtoken, secret, clientsecret, password, passwd,
apikey, authorization, cookie, setcookie, credential, credentials,
session, sessionid, privatekey
```

规则实现与测试在 `internal/evidence`（`RedactedKeyNames()` 导出集合，`TestRedactMasksSensitiveFields` 钉住）；改集合必须同批改本节与测试。

**保留期（必须落地，不允许「以后再说」）**：

- 默认 **365 天**；`EVIDENCE_RETENTION_DAYS` 可覆盖。
- 口径：`fetched_at < now - N 天` 的记录视为过期。
- **0 / 负数 / 非整数在启动期直接拒起**（`evidence.RetentionDays` + `cmd/dataservice` 装配）；不允许用 0 隐式关掉清理。
- 清理：`store.EvidenceStore.PurgeExpired`，在 schema 就绪后立即执行一次，此后每 **24h** 一次；只打删除条数日志，不参与读面判定。
- 容量上限：单条请求体 ≤ 8 MiB；分页读面 `limit` ≤ 100。超出保留期的归档不再可查（这是明确的运维口径，不是缺陷）。

**不做回放**：归档面只提供「按内容哈希查阅一条不可变记录」。设计原文（ADR-022 §5）与 UI A-06 消费契约都只要求可查阅；回放/重放消费者若将来出现，另立 ADR，不在本表上顺手扩。

### 9.6 `market.index_constituents` 口径（2026-11-30 修订：多期快照差分出区间，`DATA-INDEX-CONSTITUENTS-HISTORY`）

**归属与写者**：本仓独占。两个写者共用一张表（分工不同，不可互相替代）：

- `store.ReferenceWriter.ReplaceIndexConstituentHistory`：作业 `index_constituents_history` 的**历史回填**（整指数整段替换）；
- `store.ReferenceWriter.AdvanceIndexConstituents`：作业 `index_constituents` 的**当期推进**（增量，不再整期删当前行）。

取数面：`tushare.Client.FetchIndexWeightSnapshots`（多期，按自然月分片）/ `FetchIndexConstituents`（窗口内最新一期）。DDL 在 `internal/schema/market.go`，`schema.TableNames()` 已登记。

**权重三态（ADR-0015，2026-12-01）**：容忍只在 adapter——`index_weight` 缺列 / 空格子 / 不可解析 ⇒ `nil`，数值（含 `0`、负值、以及字符串 `"NaN"` / `"Infinity"` 经 `ParseFloat` 得到的非有限值）⇒ 原样下传；差分只「不覆盖未披露」、不折零；写面 `nil` 写 SQL `NULL`、非法值拒写（`store.ErrInvalidIndexWeight`）。旧实现里写面 `nullIfZeroFloat` 的 `0 → NULL` 静默折叠、以及 `fieldFloatPtr` 把非有限值洗成 `nil` 的路径都已删除/改道。

**为什么读面仍是 `COALESCE(weight, 0)`**：契约类型 `market.IndexConstituent.Weight` 是 `float64`，没有第三个取值可表达「未知」；对 `NULL` 报错会把「源端合法未披露」变成整个端点失败。写面拒收 `0` 之后本列**永不等于 0**，于是 `0 ⇔ 未知` 是**总编码**（`0` 只有一个含义）。若将来契约指针化（跨仓），三处一起改：契约类型 + 读面去 `COALESCE` + 写面允许 `&0`。

**库级兜底（ADR-0015）**：`CONSTRAINT ck_index_constituents_weight CHECK (weight IS NULL OR (weight > 0 AND weight <> 'NaN'::float8 AND weight < 'Infinity'::float8))`——非正或非有限由库拒（`23514`），不依赖调用方自觉；既有库由启动期受保护回填补齐（见 §9.8「漂移处置二」）。因此「本列只可能是正有限值或 NULL」是结构性事实，不是纪律。谓词里 `<> 'NaN'` 不能省：Postgres 的 float8 排序把 NaN 当作大于一切非 NaN 值（`NaN > 0` 为真、`NaN = NaN` 也为真），`< 'Infinity'` 同时排除 `+Inf`、`> 0` 排除 `-Inf`。

**字段与语义**：

| 列 | 类型 | 口径 |
|---|---|---|
| `id` | `SERIAL` | 代理键；表上没有可用来判等的业务唯一键 |
| `index_code` | `TEXT NOT NULL` | 指数代码，`000300.SH` 形式（`csi300` 等别名在 resolve 层展开） |
| `symbol` | `TEXT NOT NULL` | 成分股代码，`600519.SH` 形式 |
| `in_date` | `DATE` | 区间左端，**观测日**：历史回填 = 该票首次出现在月末快照的期日；窗口第一期就在池内也记为该期日（真实进入日未知，不往前编）。当期推进 = 本期快照日 |
| `out_date` | `DATE` | 区间右端（半开 `[in_date, out_date)`）：**首次观测到它不在快照内的下一期期日**；仍在池内 = `NULL`。同一只票调出后再进入会写两行 |
| `weight` | `DOUBLE PRECISION` | 该区间内**最后一次已披露**观测的源端原值（Tushare 百分比，`0.58` = 0.58%）；源端未披露 ⇒ `NULL`（adapter 的缺失归一，**不覆盖**上期值）；**非正值与非有限值（`NaN` / `±Inf`）被写面拒收**（`ErrInvalidIndexWeight`）且由 `ck_index_constituents_weight` 库级拦住，因此本列**只可能是正有限值或 NULL**——读面的 `COALESCE(weight, 0)` 把 `0` 唯一地编码成「未知」（ADR-0015） |

**历史回填口径（`index_constituents_history`）**：

- 参数**必填** `index_code` / `start_date` / `end_date`——不替调用方编窗口，回填区间直接决定哪一段历史有区间数据。
- 相邻月末快照差分（`syncjob.DeriveIndexConstituentIntervals`）：首期出现的票开区间；下一期缺席 ⇒ `out_date = 该期日`；再出现 ⇒ 新开一行。落库后 `as_of` 解析 `in_date <= as_of AND (out_date IS NULL OR out_date > as_of)` 与该期原始快照逐条一致。
- 写面**整指数整段替换**（同一事务：删该指数全部行 + 插入区间集）：重跑幂等、不累积重复区间，也不碰其他指数。
- 空月规则：已结束且被完整覆盖的自然月返回 0 行 = 数据质量失败（源端应每月发布）；首尾被窗口裁掉的半月、尚未结束的当月允许为空。
- 单次请求打满 7000 行 = 疑似截断，fail-loud（实测一次取 2021-2026 全长只回最近 24 期，所以必须按月分片）。

**当期推进口径（`index_constituents`）**：

- 只取窗口内最新一期（`start_date` / `end_date` 缺省 = `Now` 往前 120 天，月频下至少覆盖一期）。
- 按快照日**增量推进**：本期缺席的在册行补 `out_date`、新进插入、两期都在的只更新 `weight`（`NULL` 不擦旧值）。同一期重放幂等。
- 不再 `DELETE ... out_date IS NULL` 整期替换——那些当前行已是回填区间的一部分，整期删会把历史冲成单期快照。空响应仍是数据质量失败。

**PIT 边界（说实话）**：

- 粒度是**月末快照**：月内进出看不到，区间边界是观测日而不是真实生效日；权重不按日重建。能做月级 PIT 票池，不能回答「某月 15 日是否已在成分内」。
- `GET /index/{code}/constituents` 默认仍返回该 `as_of` 生效的成分（`[in_date, out_date)` 半开），并自报口径：`pit_eligible = true` 当且仅当该指数已有派生区间（存在 `out_date` 非空行）且 `as_of ∈ [history_from, today]`；同时带 `history_from`。早于 `history_from` 解析为空——不知为不知，不拿今天的成分回填历史。
- `?history=1` 返回**全部区间行**（不按 as_of 过滤），供票池解析方按回测区间自己筛时点成分；`pit_eligible` = 是否已有派生区间。这是 S1 出口取历史票池的读法。
- `GET /datasets/resolve` 按指数/别名解析报 `pit_eligible` 与上面同一条判据（已有派生区间且 `as_of ∈ [history_from, today]`，显式 `symbols` 恒 `true`）：`as_of` 早于 `history_from` 或晚于今天都不算可还原 —— 前者是未知、后者是在问未来的成分。上界「today」由装配层注入的时钟给（`serving.Options.Now`，缺省 `time.Now`），`store` 不读钟。

**回填实绩（2026-11-30，隔离栈 15432）**：`000300.SH` / `000905.SH` / `000852.SH` 各 **487 / 1057 / 2135** 行，覆盖 2021-01-29..2026-10-30 共 59 期；`as_of` 2021-06-30 与 2026-10-30 的解析结果与 Tushare 原始快照**逐条 symbol 相等**（diff 0），2021-06-30 进 25 / 出 25。机器判定用例：`internal/store/reference_live_pg_test.go` 的 `TestReferenceRunner_LiveIndexConstituentHistory`。

### 9.7 `ingest.sync_jobs` 租约与停机口径（2026-11-12，`DATA-GRACEFUL-SHUTDOWN`）

**新增列**：`lease_until TIMESTAMPTZ`（`ALTER TABLE ... ADD COLUMN IF NOT EXISTS`，DDL 在 `internal/schema/ingest.go`；索引 `idx_sync_jobs_lease (status, lease_until)`）。`Job` 报文形状不变——它不对外暴露。

**口径写死**（`internal/sync/store.go`，不做配置项）：

| 常量 | 值 | 含义 |
|---|---|---|
| `DefaultLease` | 60s | `ClaimJob` 写 `lease_until = NOW() + lease` |
| `DefaultHeartbeatInterval` | 20s（lease/3） | worker 续租间隔；允许连丢两拍 |
| `DefaultReapInterval` | 30s | 进程级 reaper 扫描过期租约的间隔 |

**状态机**：

- `ClaimJob`：`pending` → `running`，写 `worker_id` / `started_at` / `lease_until`（`FOR UPDATE SKIP LOCKED`）。
- `HeartbeatJob`：仅 `running` 且 `worker_id` 匹配时延长 `lease_until`；否则 `ErrLeaseLost`。worker 收到 `ErrLeaseLost` 立即取消执行，**不写终态**（行已归别的 worker）。
- `FinishJob`：终态写库带持有权校验（`worker_id` 匹配且仍 `running`），否则 `ErrLeaseLost`；终态行清空 `lease_until`。
- `ReapExpired(now)`：`running AND lease_until <= now` 的行 `retry_count+1` 后回 `pending`（`worker_id` / `started_at` / `lease_until` 清空、`scheduled_at = NOW()`）；`retry_count+1 >= max_retries` 时判 `failed` 并写 `error_message = "syncjob: lease expired and retry budget exhausted (worker crashed or stalled)"`。返回回收行数，>0 才打日志。
- `ReleaseJob(id, worker, reason)`：优雅停机交还，语义同 `ReapExpired` 的一次回收，区别是 `WHERE` 用持有权判定、失败文案带 `reason`。

**停机**：`SIGTERM`/`SIGINT` ⇒ 先 `http.Server.Shutdown`（30s 预算排空在途请求），再取消作业 ctx；worker 把在途作业 `ReleaseJob` 交还后退出，最多等 15s 再关池（超时如实记日志，遗留行的租约会被 reaper 兜底）。不会出现「停机后作业永远停在 running 且无人回收」。

**已知边界**：`lease_until IS NULL` 的 `running` 行（本列上线前领取的历史行）不被自动回收；按本机/集群实际情况用 `POST /api/sync/jobs/{id}/retry` 或一次性 SQL 收口，不为此放宽 reaper 的判据。

### 9.8 既有库约束实况核对（2026-11-12，`DATA-REFDATA-JOB-WRITE`）

**用途**：改表结构前先看这张表。它记录的是**部署库实况**与 `internal/schema` DDL 的逐项对照（PK / UNIQUE / NOT NULL DEFAULT / CHECK / 索引 / 外键），不是设计意图。形状一变就要同步本表，否则它会变成第二份过期文档。

**基准与取数方式**（部署库唯一实例 `127.0.0.1:5432/tellurion`，2026-11-12 实测）：

- 列：`information_schema.columns WHERE table_schema='market'`
- 约束：`pg_constraint`（`contype`：`p` 主键 / `u` 唯一 / `c` CHECK / `f` 外键）
- 索引：`pg_indexes WHERE schemaname='market'`（含非约束的唯一索引）
- 对照基准：`internal/schema/market.go`（21 张）+ `internal/schema/visible_at.go`（A 集 12 张的 `visible_at`）

**总览**：`market` schema 共 22 张表 = 本仓 DDL 21 张 + core 持有的 `market.index_daily`。逐项核对后 **22/22 一致**；核对曾发现 **1 处漂移**（`market.trading_calendar` 的收紧约束未在既有库落地），已于 2026-11-12 由启动期受保护回填补齐（见下）。**全库 0 个外键**，DDL 也不声明外键 ⇒ 一致（跨表引用由应用层保证）。DDL 声明的 16 个业务索引（含 1 个部分唯一索引）全部在位，无多余业务索引。

| 表 | 主键 | 唯一 / 其他约束 | NOT NULL / DEFAULT | CHECK | 结论 |
|---|---|---|---|---|---|
| `stocks` | `symbol` | 无 | `name` / `exchange` NOT NULL；`status` DEFAULT `'active'`；`created_at` / `updated_at` DEFAULT `now()` | 无 | 一致（`delist_date` 列已由幂等 ALTER 前滚） |
| `trading_calendar` | `trade_date` | 无 | `trade_date` NOT NULL；`exchange` NOT NULL DEFAULT `'SSE'`；`is_trading_day` 可空 DEFAULT `true` | `ck_trading_calendar_exchange` | **曾漂移、2026-11-12 已回填**：既有库原缺 `NOT NULL` + `CHECK`，由启动期受保护回填补齐（见下） |
| `ohlcv_daily_qfq` | `(symbol, trade_date)` | 无 | 价格 / 量 NOT NULL；`turnover` / `trade_days` DEFAULT `0`；`created_at` DEFAULT `now()` | 无 | 一致 |
| `adjust_baseline_changes` | `id` | 部分唯一索引 `uq_adjust_baseline_bootstrap (symbol) WHERE reason='bootstrap'` | `symbol` / `base_date` / `base_factor` / `reason` NOT NULL；`changed_at` DEFAULT `now()` | `ck_adjust_baseline_reason`、`ck_adjust_baseline_factor` | 一致 |
| `stock_fundamentals` | `(ts_code, trade_date)` | 无 | `ts_code` / `trade_date` NOT NULL；`available_date` 为生成列 | 无 | 一致 |
| `daily_basic` | `(ts_code, trade_date)` | 无 | `ts_code` / `trade_date` NOT NULL | 无 | 一致 |
| `ohlcv_minute` | `(symbol, ts)` | 无 | `symbol` / `ts` / 四价 NOT NULL；`source` / `ingest_time` DEFAULT | 无 | 一致 |
| `realtime_quote` | `(symbol, ts)` | 无 | `symbol` / `ts` NOT NULL；`source` / `ingest_time` DEFAULT | 无 | 一致 |
| `capital_flow` | `id` | UNIQUE `(symbol, trade_date, period)` | `symbol` / `trade_date` / `period` NOT NULL；`source` / `ingest_time` DEFAULT | 无 | 一致 |
| `sectors` | `sector_code` | 无 | `sector_name` / `trade_date` NOT NULL；`category` DEFAULT `'industry'`；`data_version` DEFAULT `1` | 无 | 一致 |
| `stock_sector_map` | `(symbol, sector_code)` | 无 | 三个字符串列 NOT NULL；`source` / `ingest_time` DEFAULT | 无 | 一致 |
| `top_list` | `id` | UNIQUE `(trade_date, symbol)` | `trade_date` / `symbol` / `name` NOT NULL；`data_version` DEFAULT `1` | 无 | 一致 |
| `limit_up_pool` | `id` | UNIQUE `(trade_date, symbol)` | `trade_date` / `symbol` / `name` NOT NULL；`limit_times` / `continuous` DEFAULT `1` | 无 | 一致 |
| `announcements` | `ann_id` | 无 | `symbol` / `ann_title` / `ann_time` NOT NULL；`source` DEFAULT `'juchao'` | 无 | 一致 |
| `news` | `news_id` | 无 | `symbol` / `title` / `publish_time` NOT NULL；`source` DEFAULT `'eastmoney'` | 无 | 一致 |
| `hot_search` | `id` | UNIQUE `(rank, snapshot_time)` | `rank` / `keyword` / `snapshot_time` NOT NULL；`source` DEFAULT `'xueqiu'` | 无 | 一致 |
| `global_ohlcv` | `(symbol, trade_date)` | 无 | `symbol` / `trade_date` / 四价 NOT NULL；`source` DEFAULT `'yahoo_finance'` | 无 | 一致 |
| `index_constituents` | `id` | 无 | `index_code` / `symbol` NOT NULL；`in_date` / `out_date` **列可空**（写侧两个写者都拒零 `in_date`；历史写者另拒 `out_date <= in_date`） | `ck_index_constituents_weight`（`weight IS NULL OR (weight > 0 AND weight <> 'NaN'::float8 AND weight < 'Infinity'::float8)`，ADR-0015） | 一致（列宽与写侧守卫的差异是有意的；`weight` 的**正有限**约束是库级事实，不靠写面自觉） |
| `dividends` | `id` | 无 | `symbol` / `ann_date` NOT NULL | 无 | 一致 |
| `splits` | `id` | 无 | `symbol` / `trade_date` NOT NULL；`currency` DEFAULT `'CNY'` | 无 | 一致 |
| `market_activity` | `id` | UNIQUE `(symbol, trade_date, source)` | `symbol` / `trade_date` / `source` / `as_of` NOT NULL | `market_activity_identity_present` | 一致 |
| `index_daily`（core 持有） | `id` | UNIQUE `(code, trade_date)` | `code` / `trade_date` / `close` / `volume` / `source` / `as_of` NOT NULL | `market_index_daily_identity_present` | 不在本仓 DDL（§9.3），仅登记实况；本仓不改不迁 |

**`visible_at` 分布**：只出现在 A 集 12 张（`announcements` / `capital_flow` / `global_ohlcv` / `hot_search` / `limit_up_pool` / `news` / `ohlcv_daily_qfq` / `ohlcv_minute` / `realtime_quote` / `sectors` / `stock_sector_map` / `top_list`），B 集（`market_activity` 用 `as_of`）与 C 集（`stocks` / `trading_calendar` / `index_constituents` / `dividends` / `splits` / `stock_fundamentals` / `daily_basic`）均无 ⇒ 与 `visible_at.go` 的口径一致。

**漂移处置一（`trading_calendar`，2026-11-12 已回填）**：

- 成因：既有库建于 2026-11-10，`exchange` 的 `NOT NULL` + `CHECK` 是 ADR-0009（2026-11-11）之后加进 DDL 的；`CREATE TABLE IF NOT EXISTS` 不会回改既有表。
- 回填路径：启动期 `schema.ApplyGuardedConstraints`（ADR-0009「既有库回填路径」）——先查 `pg_constraint` / `pg_attribute` 判幂等，再 `SELECT` 校验无 NULL、无越界值，通过才 `SET NOT NULL` + `ADD CONSTRAINT`；校验不通过只打 **WARN**（违规行数 + 样例）、不加约束、服务照常启动。
- 实测：2026-11-12 重启 data-service 后，`ck_trading_calendar_exchange` 在位、`exchange.attnotnull = true`；1,096 行全为 `'SSE'`，回填未改任何数据。
- 三处同步：`internal/schema/market.go`（`CREATE TABLE` 定义）→ `internal/schema/guard.go` + `cmd/dataservice` 的 `applySchema`（启动执行）→ 本节（核对基准）。以后若再加「建表定义里有、既有库可能缺」的约束，三处一起改，并补 PG 用例。

**漂移处置二（`index_constituents.weight`，2026-12-01 新增，ADR-0015）**：

- 目标：把「`weight` 只可能是**正有限值或 NULL**」从**应用层纪律**（写面 `checkIndexWeight`）升级成**库级事实**——手写 SQL / 第二个写者同样被拦。读面 `COALESCE(weight, 0)` 的「0 ⇔ 未知」总编码只在这条约束成立时才立得住。
- 落点：`internal/schema/market.go` 的建表定义新增具名 `CONSTRAINT ck_index_constituents_weight CHECK (weight IS NULL OR (weight > 0 AND weight <> 'NaN'::float8 AND weight < 'Infinity'::float8))`；既有库由 `GuardedConstraints()` 的第二条回填补齐（`GuardedConstraint.Check` 支持任意谓词，违规判定取 `NOT (<Check>)`）。
- 判据：`internal/schema/schema_test.go`（建表定义 + 回填清单两处必须在位，且含 NaN/Inf 两条断言）、`internal/schema/guard_pg_test.go`（干净 legacy 表补上 / 有 0 权重行只 WARN 跳过 / 补上后 0 与 NaN、±Inf 都被拒）、`internal/store/reference_write_pg_test.go`（**绕过 Go 写面直接 SQL 插 `0` / 负值 / `NaN` / `±Inf` ⇒ 库拒 `23514` + 约束名**，NULL 与正值可写）。
- 既有库若已有 0 权重行：启动期只 WARN（违规行数 + 样例）、不加约束、服务照常启动；修数后重启即补（框架行为，见上）。

## 10. TimescaleDB hypertable 目标形态与迁移 0002（2026-12-01，`I-V04.P2` / ADR-047）

> **目标形态（ADR-047 D1）**：V1 生产宽表 = PostgreSQL 内核 + `timescaledb` 扩展的 hypertable，
> **不允许**用原生普通表/分区表替代。本条只改物理形态：逻辑内容、`visible_at` 口径与
> `dataset_snapshot_hash` 六分量都不变（ADR-047 D2）。

- **代码**：`internal/timescale/ddl.go`（声明清单 `Hypertables()` + 幂等 `Statements()`）、
  `internal/timescale/verify.go`（启动门 `Boot()`：扩展缺失/版本 < `MinVersion`（2.17.2）即返回带修复命令的错误；
  `VerifyHypertables()`：清单里还不是 hypertable 的表）。
  `market.index_daily`（core 持有）与 `quant.*` **不在**本仓 hypertable 范围（ADR-047 D4：不跨 schema 代建）。
- **迁移**：`migrations/0002_market_hypertables.{sql,down.sql,verify.sql}`。up = 确保扩展存在 +
  5 条 `create_hypertable`（`if_not_exists` / `migrate_data` 幂等）；verify = 逐表对拍分区列/分块间隔/chunk 数；
  down **故意 `RAISE EXCEPTION` 拒绝执行** —— 回滚以备份还原或演练过的重建为准，不允许把删 hypertable 元数据当回滚（D5）。
  三份脚本与 `ddl.go` 由 `TestMigrationSQLMatchesDDL` 逐条对账，漂移即红。
- **已转的 5 张（本条）**：

  | 表 | 分区列 | 分块间隔 |
  |---|---|---|
  | `ohlcv_minute` | `ts` | 1 day |
  | `realtime_quote` | `ts` | 1 day |
  | `ohlcv_daily_qfq` | `trade_date` | 30 days |
  | `global_ohlcv` | `trade_date` | 30 days |
  | `daily_basic` | `trade_date` | 30 days |

- **未转的表与原因（如实）**：TimescaleDB 要求**所有唯一索引含分区列**（2026-12-01 实测：
  对 `capital_flow` 直接 `create_hypertable` 报 `cannot create a unique index without the column "trade_date" (used in partitioning)`）。
  因此 `capital_flow` / `top_list` / `limit_up_pool` / `hot_search` / `market_activity`（`BIGSERIAL` 主键）、
  `news` / `announcements`（业务 id 主键）、`adjust_baseline_changes`（按 symbol 的部分唯一索引）、
  `index_constituents` / `dividends` / `splits`（自增 id 主键）需先改主键形状（属 `internal/schema` 的另一张单），
  本单不改表形状；`trading_calendar` / `stock_fundamentals` / `stocks` / `sectors` / `stock_sector_map`
  是参考数据、报告期快照或维度映射，不是按时间追加的观测流，不转。
- **证据**：`reports/v2/E-V04-3/`（`explain.txt` = `pg_extension` / `hypertables` / 计划期裁剪 /
  `Chunks excluded during startup: 9` / 行数抽样；`report.md`；`mutation.log` 两条破坏验证）。
  载体是 W1-02 的钉版本容器（`127.0.0.1:15433`，`timescaledb 2.17.2-pg16`），不是宿主原生 PG16。



