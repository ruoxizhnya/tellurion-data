---
status: active
last-verified: 2026-12-06
verified-by: 2026-12-06 V3.0 M0 `UniverseSpec` owner 落地：新增 §2「UniverseSpec 登记与 as_of 解析」（不可变登记账 / hash 派生值逐字节回环 / 显式名单非 PIT / 缺 listing 不可判 / 退市闭区间；50 票夹具 20 退市 + 30 存续）；此前：2026-11-30 as-built 对账：订正 `/api/factors/:name` 的跨仓边——core 是 410 退役壳（ADR-041），不再转发本仓；本仓无 `/factors/:name`。此前：2026-11-30 `DATA-V2-DATASET-HASH-PARITY`（§2「dataset 身份对拍」，路线 B）与 `DATA-V2-RESOLVE-AUTH`（空版本 ⇒ 200 + 空串）；此前：2026-11-30 v2 施工收口——新增 §2「数据版本 `data_version`」（批次坐标 + 内容指纹，四点用例）与「只读研究快照导出」（PIT / 不可变 `export_id` / 未引用 7 天清理 / 无对象存储时流式零落盘），不变量 12–13；此前：2026-11-30 文档复核（新增 v2 目标指针 / 目标增量节与本次治理修复；仅文档复核，未重验代码现状）；更早：代码-文档对齐审计 —— 传输/调度归属按 `a96d836` 后代码订正；作业层链路与 `/api/sync/*` 实际接线核对
---

# Dataflow — tellurion-data

> 目的：把「数据从哪来、在谁手里变形、到哪去」写死。**任何跨仓数据交换都必须能在本图上找到一条边**；找不到 = 这段代码在偷偷建第二条路。

## 1. 主链路

```
[Tushare] [东财] [雪球/Yahoo] [巨潮/HKEX] …        ← connector / 数据源模块（内置 12 + 外部模块，按 `DATA_SOURCES` 挂载）
        │ 字段映射 + 声明 TimeSemantics / FrequencySpec
        ↓
[归一化]  Normalizer（共享函数） + ValidatePoints + GatePoints + Deduplicate
        │ 统一成 UnifiedDataPoint（含 visible_at、幂等坐标）
        ↓
[装配]  internal/assembly —— `ingest.UnifiedDataPoint → store.Point` 的唯一投影处
        │ 两条入口在这里汇成**一条**链：HTTP 投点 / 作业层（2026-11-10 起在本仓，ADR-0006）
        ↓
[存储]  market / ingest（本机实例已于 2026-11-10 完成 `SET SCHEMA`，现状见 db-schema.md §1/§9）  ← 内容真相源，DDL 唯一 owner = 本仓；写面 = `BulkInsert`
        ↓
[aggregator]  PIT 过滤 · 频率聚合 · 票池解析 · 快照 hash · 缓存   ← 对外唯一面
        ↓  /datasets/resolve · /datasets/{hash}
core（回测/实盘）   analytics（基准/归因）   strategy（资产）   agent（实验）

写路径的跨仓边（2026-11-10 起）：
  本仓作业层（`/api/sync/jobs` → worker：取数 + 归一，传输在本仓）
      ──POST /ingest/points（≤10000 点、≤8 MiB；`visible_at` / `ingest_time` 不在投送面上）──▶
  [装配] → [存储]
  超限 / 缺锚点 / 换源冲突 ⇒ **整批拒收**（413 / 400 / 409），一行都不落

（过渡路径，已收口）因子读面：core `cmd/analysis` 的 `/api/factors/:name` 是 **410 退役壳**（ADR-041），不产生到本仓的转发；本仓 `/factors/:name` 已按裁-14 撤掉 ⇒ 两侧都没有活跃读面。
```

> **频率分表与聚合口径**（`tellurion:docs/SPEC.md` 频率词表）：`1m` = `ohlcv_minute` 原样；`1d` = `ohlcv_daily_qfq`（唯一进回测的口径）；`15m` **由 1m 聚合产出、不物化**，每次取数实时聚合。图中与 §2 的「频率聚合」只指这一种。
> **代码落点（2026-10-25，H4 ②）**：图中「归一化」的聚合与 PIT 两段在 `tellurion-data:internal/normalize`，**ETL 编排（`Registry.Fetch` / `ETLPipeline` / `ValidatePoints` / `GatePoints` / `Deduplicate`）在 `tellurion-data:internal/ingest`**；**「装配」在 `tellurion-data:internal/assembly`**——ADR-0004 第 2 条那句「投影在装配层完成」的那个装配层，两条入口（`POST /ingest/points` 与 `Pipeline`）共用它，免得「跳过 / 去重 / 闸门」的计数口径分叉；「aggregator」在 `tellurion-data:internal/serving`；存储的**读面（四个取数 port）与写面（`BulkInsert`）都在** `tellurion-data:internal/store`（`visible_at` 只从列里取、缺列交 PIT 整批拒收；写面只落 A 集表）。**传输与调度在本仓（2026-11-10 起）**：`internal/transport/*` 持有 connector 的 HTTP/SDK 客户端，`internal/sync` 持有 `sync_jobs` → worker → executor 的调度；core 的 `pkg/data` / `cmd/data` 已于 `a96d836`（2026-11-08）整体删除，**core 对 `market.*` / `ingest.*` 的同步写点归零**（裁决 ⑰ 的 `market.index_daily` 除外）——点数以 grep 为准，见 `db-schema.md` §9.4。
> **因子边（裁-14，2026-10-25）**：本仓**不提供因子读面**——`/factors/{name}@{hash}` 已撤掉。因子**值**按 ADR-037 在 core run setup 现场求值、物化到 run 级内存（`factor_cache` 已于 Migration 066 删表；`factor_returns` / `ic_analysis` 的写仍在 core `pkg/storage/cache.go`）；`pkg/data` 与 `cmd/data/handlers_factor.go` 已于 `a96d836` 删除。core 的 HTTP 门面 `/api/factors/:name` 已是 410 退役壳（[handlers_proxy.go](https://github.com/ruoxizhnya/tellurion/blob/main/cmd/analysis/handlers_proxy.go#L267-L270)，ADR-041），**不转发到本仓**；这条跨仓边已关闭，不是待裁项。**上移触发条件（任一成立再启动整体迁移）**：① C 类生产需要横向扩容；② 出现第二个不接受 core API 的消费方。常驻 404 比没有路由更坏——调用方会把 404 读成「该数据集没有该因子」。

## 2. 关键时序

### 取数（读路径，热）
0. **鉴权闸**（2026-10-25，2026-11-11 按 `servedPolicy` 校准）：每个请求先过 `requireAuth`——`/healthz` / `/readyz` 公开；`/datasets/*` 与 7 条 G3 只读面接受 `service` / `viewer` / `trader` / `admin`；`POST /api/v1/ohlcv/bulk` 任意已认证；`POST /ingest/points` **只有** `service` / `admin`；`/api/sync/*` 作业创建/取消/重试与 `schedules/{id}/run` = `trader` / `admin`，排程增删改/切换 = `admin`，读面 = `service` / `viewer` / `trader` / `admin`（逐条见 `api-schema.md` §1）。
   未装配 Authorizer → 503 `auth_unavailable`，无凭证 / 坏 token → 401，越权 → 403；通过后才进入 aggregator。无 secret 时是第 2 态：**回环绑定**下读面公开、写面 503 `auth_unavailable`，非回环绑定且未声明则拒绝启动；只有逐字声明 `AUTH_INSECURE_EXPOSURE=loopback-published` 才进入全放行的第 3 态。
1. 调用方 `GET /datasets/resolve?universe=csi300&from=…&to=…&freq=1d`
2. aggregator：票池解析 → 按 `visible_at <= as_of` 过滤 → 频率聚合（口径见 §1 注）→ 算 `dataset_hash`3. 返回 `{dataset_hash, metadata}`；调用方拿 hash 请求 `/datasets/{hash}`
4. 命中缓存直接返回；未命中从 `market` 读并回填

> **红线**：热读路径**仅供 run 前一次快照预加载**（回测启动前取完全区间进引擎快照），**禁止在回测循环内调用**——策略运行时不得直查数据面（`tellurion:docs/SPEC.md`「快照预加载，不许运行时查询」）。

### 启动期：数据源挂载（ADR-0013）

0. `cmd/dataservice` 先 `sources.Register()`（模块清单，每个模块在自己包里 `ingest.RegisterModule`），再 `ingest.ParseMountConfig(os.Environ())` 读 `DATA_SOURCES`（链优先级）与 `DATA_SOURCE_<NAME>_<KEY>`（模块配置），最后 `assembly.Mount` 装出注册表。
   - 全空 = 历史默认（12 个内置按声明顺序登记，外部模块按名字排序接在后面）；
   - `DATA_SOURCES` 非空 = 列出的模块排到链首且保留自身启停判定，未列出的模块**仍然登记、但一律关闸**（声明面与写面需要它，出网不需要它）；
   - 配置点了没注册的模块 / 工厂失败 / 模块名与 `adapter.Name()` 不符 ⇒ **启动期失败**（`ErrModuleNotRegistered` / `ErrModuleInvalid`），不进作业层。

### 入库（写路径，冷）
1. 触发：`POST /api/sync/jobs`（本仓作业层；调度器按 `sync_schedules` 投递）→ `sync_jobs` → worker 领取 → executor → ETL（下面 2–6 步）
   - **历史形态（H4，capital_flow / top_list）**：core 的 executor 只跑 2–3 步（取数 + 归一），再 `POST /ingest/points` 投进本仓——该形态已随 core `pkg/data` 退役（`a96d836`，2026-11-08）消失。今天 2–6 步都在本仓进程内；`POST /ingest/points` 保留为「别人取数、本仓落库」的接缝，走同一条链的后半段（ADR-0006）。判据不变：闸门与幂等在落库那一侧。
2. connector 取数（`ingest.Registry.Fetch`：按 data_type 的链依次尝试，可重试错误换源、不可重试立即返回、disabled 跳过）→ 声明 `TimeSemantics` / `FrequencySpec`
3. `Normalizer` 映射成 `UnifiedDataPoint`（`ingest_time` 由 pipeline 时钟统一填；载荷为 nil 的点只计入 `skipped`）
4. `ValidatePoints` 拒收形态不合法（缺 symbol / trade_time / data）
5. **`GatePoints`**（`internal/ingest`）按该 data_type 的**声明锚点**逐点校验：任一点缺锚点 ⇒ `ErrVisibleAtMissing`、坏值 ⇒ `ErrAnchorInvalid`，**整批拒收且不触达 store**
6. `Deduplicate` 按幂等坐标（symbol + data_type + trade_time）去重 → `store.BulkInsertWithOptions` 写 A 集表：`ON CONFLICT DO NOTHING` + 内容比对（排除易变列 `ingest_time`）；同内容 no-op、同主键异内容 `ErrContentConflict` 整批回滚；`extra.overwrite=true` 时改为 `ON CONFLICT (pk) DO UPDATE`（覆盖重算，ADR-0011）；B/C 集 data_type 拒写（`ErrWriteTableNotInASet` / `ErrUnmappedDataType`）。`persisted` 口径 = **请求点已就位**（新插入 + 同内容 no-op），不是新增行数

> **红线**：同步 HTTP 端点**不得承载无界批量**——无界批量一律走作业层（`POST /api/sync/jobs` → `sync_jobs` → worker → executor → ETL，`tellurion:docs/SPEC.md` DATA-10）；HTTP 灌数入口只许单次有界任务（DATA-12：以「没有无界批量问题」为前提）。
> **这条红线现在执法在本仓**（2026-10-25，H4 ②）：`POST /ingest/points` 有 `assembly.MaxPointsPerRequest = 10000` 与 8 MiB 报文上限两道门，超限**整批拒收 413**，既不截断也不「写前 N 条」。代价如实登记：调用方必须按上界分片，一片一个请求，于是一次作业跨请求失败时**已落的那片不回滚**——作业层的「整池一次」原子性从来就不在跨仓这一侧，读 `sync_jobs.error_message` 时要按分片理解。

### 参考数据（旁路点位链，ADR-0008 / ADR-0012）
`stocks` / `trading_calendar` / `index_constituents` / `index_constituents_history` / `fundamentals` / `daily_basic` 是 C 集参照表（无 `visible_at`、无 data_type 声明），不走上图，走一条短链：

1. `POST /api/sync/jobs` 或排程以**保留 job_type**（`stocks` / `trading_calendar` / `index_constituents` / `index_constituents_history` / `fundamentals` / `daily_basic`）入队；
2. `Runner.Execute` 在 `FetchRequestFromParams` **之前**分流给 `ReferenceRunner`（参考数据作业不会掉进点位管线）。`fundamentals` / `daily_basic` 与 data_type 同名，但参考腿优先；
3. `ReferenceTransport` 取数（`stock_basic` / `trade_cal` / `index_weight` / `fina_indicator` / `daily_basic`）→ `store.ReferenceWriter` 写库：`ON CONFLICT` upsert（**后到者覆盖可变列**，不做内容比对整批回滚）；指数成分腿例外，见下一条。
4. **指数成分腿（2026-11-30，`DATA-INDEX-CONSTITUENTS-HISTORY`）**：`index_weight` 是月频快照、不带宽区间，写入分两种口径——`index_constituents` 取最新一期按快照日**增量推进**（新进插入 / 调出补 `out_date` / 存量更新权重）；`index_constituents_history` 取区间内**全部月末快照**（按月分片绕开单次 7000 行上限），相邻两期差分出 `[in_date, out_date)`（首次出现期为 in_date、首次观测缺席的下一期为 out_date、仍在池内为 NULL、权重取区间内最后一次非空观测）后**整指数整段替换**。区间语义与 PIT 边界见 `db-schema.md` §9.6。
4. **字段契约 fail-closed**：`stock_basic` 必填 `ts_code` / `symbol` / `name` / `list_date` / `delist_date`，`trade_cal` 必填 `cal_date` / `is_open`；缺列或改名 ⇒ `ErrTransportDataQuality`，作业在开事务前失败（不会把退市票静默写成 `active`，也不会把整天静默写成非交易日）。多余列显式忽略。fixture 与线上核对见 `internal/sync/testdata/` + `internal/sync/reference_contract_test.go`。
5. **财报口径（2026-11-12，ADR-0012）**：`fina_indicator` 按**报告期**区间（`start_date` / `end_date` = 报告期截止日）一次拉全；`trade_date` = 报告期 `end_date`，`ann_date` 原样保留。PIT 只认 `available_date`（生成列 `COALESCE(ann_date, trade_date)`）——三季报 9/30 截止、10/25 披露，回测在 10/25 前看不到它。源端没给的字段落 `NULL`，**不折成 0**；响应 `fields` 会剔除全空列，解析必须按响应自报的列名建映射（按固定下标会把 `roe` 写进 `pe`）。另：`fina_indicator` **不提供 `pe/pb/ps`**（实测 `fields` 无这三列），估值字段由下一条的 `daily_basic` 腿补。
6. **行情面估值口径（2026-11-12，ADR-0012 追加节）**：`daily_basic` 按**交易日**区间（`start_date` / `end_date`）逐票拉回，落 `market.daily_basic`，主键 `(ts_code, trade_date)`。PIT 判据是 `trade_date`（收盘后可见），不是公告日——所以它与财报**分表**：财报是「每个报告期一个人点值」，估值是「每个交易日一个截面值」，粒度与唯一键都不同。源端没给的估值列落 `NULL`（**不折成 0**）；解析按响应自报的 `fields` 建列名映射（与财报同一条教训：按固定下标会把 `pe_ttm` 读成 `pe`）。

它不经过 `ValidatePoints` / `GatePoints` / `Deduplicate` / `BulkInsert`。参照表的语义是「后到者覆盖」而不是「历史不可改」，硬套点位闸门只会把合法的名称/状态变更判成冲突；财报更正/追溯调整同理。

### 复权基准与重算（ADR-0011）

**基准定义**：`前复权价 = 当日价格 × 当日复权因子 / 该 symbol 的全局基准因子`。基准因子由 `market.adjust_baseline_changes` 的最新一条记录固定，**不随 `start_date/end_date` 变化**——同一 `(symbol, trade_date)` 在任意窗口下 `close` 相同。

**建基准（只发生一次）**：取数时按序解析（`tushare.resolveBaseline`）：
1. 账本有该 symbol 的最新记录 ⇒ 用它；
2. 无账本但 `market.ohlcv_daily_qfq` 已有该 symbol 行 ⇒ 用 `MAX(trade_date)` 及其当日因子，append 一条 `reason=bootstrap`（老实现的基准就是当时窗口的最新交易日，那一行必然已落库，是对旧口径最忠实的重建）；
3. 首次入库 ⇒ 用本次窗口的最新因子，append 一条 `reason=bootstrap`。

基准一旦建立**不自动推进**：否则每个增量作业都要重写全部历史。`bootstrap` 每 symbol 只有一条（局部唯一索引），并发首拉时输的一方读回赢家的基准再算价格。

**改基准（显式、可审计）**：`POST /api/sync/jobs` 带 `extra.baseline_date` + `extra.overwrite=true`（缺一即 400）。取数按新基准重算，账本 append 一条 `reason=manual`、`previous_date/previous_factor` 齐全的记录；同一基准重放不追加。写入用 UPSERT 覆盖受影响区间，重跑幂等（行数不变、内容哈希不变）。变更后的价格与原口径的差异可由新旧基准因子算出（`close_new / close_old = base_old / base_new`）。

**为什么不能按窗口算**：qfq 基准随窗口漂移会让「同参回测」的结果取决于数据是分几次、按什么窗口拉进来的；且 `ON CONFLICT DO NOTHING` 下想对齐旧行必须先手工删行。两者都违背「数据面唯一写者、可审计」。

### 数据版本 `data_version`（DATA-V2-DATA-VERSION-SEMANTICS，2026-11-30）

`/datasets/resolve` 回显的 `metadata.data_version` 是**数据内容的坐标**，不是查询时刻：

```
<频率>:<水位日期>+n=<行数>#c=<内容指纹>
例：1d:2025-12-31+n=9780#c=3f9a1c0d7b2e4a68
```

| 分段 | 来源 / 口径 | 说明 |
|---|---|---|
| `<频率>` | `store.versionSource` | `1d` 读日线表；`1m` 读分钟表；`15m` 不物化，按 1m 表取（与取数口径同一处映射） |
| `<水位日期>` | `MAX(时间列)` | 该频率表的批次水位；**空表返回空串** ⇒ resolve 回 200 + 空 `data_version`（未登记，DATA-V2-RESOLVE-AUTH），既不编造 `1d:0` 也不拒收 |
| `+n=<行数>` | `COUNT(*)` | **该频率表全表行数**，不是本次窗口 / 票池的行数。补历史不改水位时它仍会变，是批次规模坐标 |
| `#c=<16hex>` | `internal/serving/version.go` | 内容指纹 = sha256(解析后票池 + 数据集确定性编码 digest) 前 16 位，与 `Dataset.Digest` 同源 |

三条硬语义（用例 `TestDataVersion_*` 钉住）：

1. **内容 / 批次派生**：同一批数据两次 resolve 同值；改一行行情（价格订正）或票池变化 ⇒ 值必变；
2. **可复算**：`data_version` 可由「批次坐标 + 内容指纹」离线复算，算法唯一实现是 `composeDataVersion` / `ParseDataVersion`；
3. **不是时钟派生**：查询时刻、日切日期都不进版本——否则同一份数据在两天里算出两个身份，`dataset_snapshot_hash` 会全量失效。

> 为什么内容指纹必须进版本：`dataset_snapshot_hash` 的六分量里只有 `data_version` 能承载「同一批次内改了一行」。只用水位 + 行数时，价格订正既不挪水位也不改行数 ⇒ 同 hash 指向不同内容。代价如实登记：`COUNT(*)` 是 run 前一次的全表扫描，不在逐 bar 路径上（§2 红线）。
>
> 「已登记 / 未登记」的唯一判据是 `ParseDataVersion` 的形状匹配。旧值、供应商批次号等未登记版本**不进**一致性判定，导出面会显式标注（见下文「只读研究快照导出」）。

### dataset 身份对拍（DATA-V2-DATASET-HASH-PARITY，路线 B，2026-11-30）

目标：同一请求下 core 与 data 两侧 `dataset_snapshot_hash` **逐字节相等**。两侧曾各改一次口径（core 把 `adjustment_basis` 扩成 `qfq+unpinned` / `qfq+snapshot@…;anchors=…`，日历各取本仓），导致同数据两个 hash——身份不可对拍，重放证据链无法闭环。

选定路线 B（历史 hash 不动）：**core 从 `/datasets/resolve` 的 `metadata` 取 `adjustment_basis` 与 `calendar_hash` 填入身份，data 是这两个分量的唯一产出方**。data 侧承诺：

1. `metadata.adjustment_basis` 是**裸口径**（`qfq` / `hfq` / `none`），逐字节等于请求值，不追加 `+unpinned` 之类的锚点后缀——锚点摘要属于 provenance，不属于 dataset 身份；
2. `metadata.calendar_hash` = `contracts.CalendarHash(真正参与 hash 的那份交易日轴)`，与 `snapshotInput` 用的是同一份日历（`Cache.validateEcho` 在落缓存时就把不一致拒成 500），不是另算一份；
3. 其余四个分量（universe_hash / window / frequency / data_version）本来就由 data 回显。

对拍用例 `TestDatasetHashParity_ResolveEchoIsIdentityInput`：只从 resolve 回显构造 `contracts.DatasetSnapshotInput`，要求 hash 与 `dataset_hash` 相等；失败信息按分量打印 diff。破坏验证：给 `adjustment_basis` 加后缀或让 `calendar_hash` 换一份日历，用例红且指向对应分量。

### 只读研究快照导出（DATA-V2-READONLY-SNAPSHOT-EXPORT，2026-11-30）

`GET /datasets/{hash}/export?format=json` = **一次 `resolve` 的持久化**（`ADR-042` D1）：导出由 `Snapshot` 读回的物化数据生成，不重新取数、不重新算 hash、不新建 Manifest。

```
ExportPackage {
  export_id, dataset_hash, format, as_of,
  data_version_registered,        // false ⇒ 该版本「未登记」，禁做重放一致性判定（D7）
  metadata { universe(+hash), window, frequency, data_version, calendar_hash, adjustment_basis },
  bars { symbol: [ {…OHLCV, visible_at} ] }
}
```

四条硬规则：

1. **导出即 PIT（D10）**：逐行验 `visible_at <= as_of`；出现未来行或行缺 `visible_at` ⇒ **导出失败**（500 `export_pit_violation`），绝不静默丢弃那一行。包的 `as_of` 来自数据集本身，不提供改 `as_of` 的参数——需要另一个 `as_of` 就是另一份导出包（先按新 `as_of` 重新 resolve）。
2. **不可变 + 幂等（D6）**：`export_id = sha256(hash | as_of | format)[:16]`，只是**存储坐标**（身份仍是 `dataset_snapshot_hash`）。同 `export_id` 同字节 = 幂等命中；同 `export_id` 异字节 = 500 `export_conflict`，**不覆盖**。`X-Export-SHA256` 是包字节指纹，同一请求两次必须相等。
3. **不落生产面（D2）**：导出物不进生产库、不进缓存、不注册为可交易资产；产物落在研究区对象存储或直接流给调用方。
4. **存储与清理（D6）**：宿主机没有对象存储 ⇒ `httpapi` 不装 `ExportStore` ⇒ **流式返回、服务端零落盘**，不因缺基础设施阻塞；装了则按 `export_id` 落不可变副本。未被任何 run / 研究任务引用的对象 7 天后回收（`ExportTTL` / `ExportRetentionCutoff`），被引用的对象随引用 run 的保留期（core 的 `CORE-RESULT-RETENTION`），不由本仓回收。清理截止时间由调用方注入，用例不依赖真实等待。

> 「未登记」的判据是上一节 `ParseDataVersion`：`data_version_registered=false` 的包**原值照回显**（否则六分量 hash 不可复算），但消费方不得据此声明重放一致。
>
> 用例：`TestSnapshotExport_FutureRowRejected`（未来行 500 + 明确码）、`TestSnapshotExport_ImmutableAndIdempotent`（两次逐字节一致 + 命中同一对象）、`TestSnapshotExport_UnregisteredVersionLabeled`、`TestSnapshotExport_ConflictIs500`；构建与清理策略在 `internal/serving/export_test.go`（`TestBuildExport_*`、`TestMemoryExportStore_ReapsUnreferencedAfterTTL`）。

### 快照身份登记与只读身份面（DATA-V2-DATASET-IDENTITY-READ，2026-12-01）

`dataset_snapshot_hash` 只回答「这份快照是什么」，不回答「它**何时**被物化过、当时登记的是哪一版」。而按 hash 取数（`/datasets/{hash}`）只读进程内缓存，重启后连「这个 hash 存在过」都说不出来；导出面又会重新物化当前库内数据（订正后旧 hash 不可复算）。本段补的是那一条**只读登记**：

`resolve` 成功且身份成立（`data_version` 非空）时追加一条：

```
RegisteredSnapshot {
  identity { dataset_snapshot_hash, data_version, components{六分量}, sampling{rows, symbols, digest} },
  data_version_registered,   // 版本串是否登记形状：false ⇒ 禁复用、禁声明重放一致（ADR-043 D2）
  as_of,                     // 本次物化的可见上界
  resolved_at,               // **首次**可见时刻（同一 hash 重复 resolve 不推后）
  pit_eligible               // 本次票池能否按 as_of 原样还原
}
```

`GET /datasets/{hash}/identity` 只读这条登记：200 原样返回；未登记（从未 resolve 过，或当时 `data_version` 为空、身份不成立）⇒ 404 `dataset_identity_not_registered`。

四条硬规则：

1. **登记即事实**：同一 hash 二次登记必须完全相同（`ResolvedAt` 除外，保留首次可见时刻）；不同 ⇒ `ErrIdentityMismatch` **零写入**，绝不覆盖——否则历史 hash 会被悄悄指向另一份数据。
2. **不现算**：身份面不重新物化当前库，查不到就是 404。数据订正后旧 hash 不可复算，现算出来的不是历史身份（ADR-043 D3）。
3. **形态**（`DATA_DATASET_IDENTITY_DIR`）：有值 ⇒ 追加式 JSONL 轻量索引（不建表、不建 Manifest），跨重启可查；未设 ⇒ 进程内登记，重启后一律 404（fail-closed），启动日志留 WARNING 点名该变量。
4. **登记失败即 resolve 失败**：不许一边返回 hash 一边没登记上身份（用例 `TestResolve_FailsClosedWhenRegistrationFails`）。

> **复用判据（给报表 / agent / 校准）**：缓存或落库复用一段行情，key 必须是 `dataset_snapshot_hash`；复用前先查身份面 —— 404 或 `data_version_registered=false` ⇒ 不得复用、不得声称重放一致。行情本体仍走 `/datasets/resolve` + `/datasets/{hash}`（本仓不另开逐 bar 读面，实时性由 `as_of` 表达）。
>
> 用例：`TestMemoryIdentityRegistry`（幂等 / 拒绝覆盖 / 缺 hash 与缺版本）、`TestFileIdentityRegistrySurvivesRestart`（重启可查、重复登记不追加行、冲突零写入）、`TestFileIdentityRegistryRejectsCorruptedIndex`（坏行 / 自相矛盾即拒起）、`TestResolve_RegistersSnapshotIdentity` / `TestResolve_IdentityIsHistoricalFactAfterContentChange`（内容变 ⇒ 新 hash，旧 hash 登记仍是旧版本）、`TestDatasetIdentityReadFace` / `TestDatasetIdentityNotRegistered` / `TestDatasetIdentitySurvivesRestart`（HTTP 面 200/404/逐字节一致）。

### UniverseSpec 登记与 as_of 解析（V3.0 M0，2026-12-06）

**位置**：本仓是 `UniverseSpec` 的 owner。`ResearchSpec` / `LabelSpec` / `ResearchProtocol` 分别归
orchestration / analytics；本仓**不建第二证据账**、不复制 `run.run_evidence`、不做全市场动态股票池。

```
POST /internal/research/universes                    # 登记（严格解码 → 契约校验 → canonical/hash 重算 → 只插不改）
GET  /internal/research/universes/{id}/{version}      # 读回（重算 canonical/hash 并逐字节对拍）
POST /internal/research/universes/{id}/{version}/resolve   # 按 as_of 解析成员（只读）
```

**链路**：`internal/universe`（适配 contracts/research：哨兵翻译 + 登记行绑定 + 解析）→
`store.UniverseSpecStore`（`market.universe_specs` 不可变登记账）→ `internal/httpapi/research_universe.go`
（参数 / 状态码 / JSON）。canonical 与 hash **只在 contracts/research 实现**；本仓不手写第二份编码。

**四条硬规则**：

1. **登记即冻结**：无 UPDATE，同 `(id, version)` 异内容 409 `universe_immutable`；修订 = 新版本，旧版本永久可读。
2. **hash 是派生值**：`content_hash` 不进 canonical；服务端重算并逐字节比对库内 canonical，不符即 500
   `universe_integrity`（编码漂移会让同一份内容得到两个 hash）。
3. **显式名单不是 PIT 合格**：解析恒回 `pit_assertion=not_asserted` / `pit_eligible=false`；
   bar 读取仍走 `store.ReadBarsAsOf` 的 `visible_at` 闸门（ADR-049)。
4. **缺 listing 数据与退市边界**：逐票必须对上 `market.stocks` 的 `list_date` / `delist_date`；
   缺行 / 上市日 `NULL` / 与 spec 不一致 ⇒ `unavailable` + 整体 `status=incomplete`（200，但不入选）；
   `as_of = delisted_on` 当天仍在市，次日标 `delisted` 且不入选（退市后不得伪造成交）。

**50 票研究夹具**（`internal/universe/testdata/universe_50.json`）：20 只退市 + 30 只存续，
逐票 `inclusion_reason` / `source_ref` / `listed_on` / `delisted_on`，
`registration_mode=retrospective_replay`、`evidence_eligibility=research_only`、`pit_assertion=not_asserted`。
它是 `E-V44-2` 的**事后**协议化重放夹具：不得声称事前预注册、全市场代表性或 champion 晋级资格。

> **用例**：`internal/universe` 的 `TestFixture50_RegistersRetrospectiveResearchOnly` /
> `TestUniverseSpecHashMismatch` / `TestUniverseSpecUnknownField` / `TestDelistedMembership` /
> `TestMissingListingDataUnavailable` / `TestMarketWindowMismatchUnavailable`；
> `internal/httpapi` 的 `TestResearchUniverseRegisterAndRead` / `TestResearchUniverseHashMismatch` /
> `TestResearchUniverseResolve` / `TestResearchUniverseResolveMissingListing` /
> `TestResearchUniverseFailClosedWhenUnwired`；真库腿 `TestUniverseSpecStore_PG_RestartRead` /
> `_Immutable` / `_HashConflict` / `_ChecksRejectFakePIT`。

## 3. 失败模式（每一处 fail-closed 都要能指名）

| 失败点 | 症状 | 兜底 |
|---|---|---|
| connector 漏声明时间语义 | 数据可能前视 | `ErrDeclarationMissing` 在**注册期**拒收（`Registry.Register`，已有测试；旧名 `ErrNoTimeSemantics` 作废） |
| `visible_at` 用错锚点 | 回测虚高、实盘崩 | 归一化层强制：锚点=**披露日（ann_date）**，不是报告期截止日（`tellurion:docs/SPEC.md` 时间语义）+ 用例钉住财报场景 |
| 上游改了历史数据 | 同参回测结果漂移 | `dataset_hash` 变化 → 结果可追溯到"哪版数据" |
| 缓存串号 | 返回别人的数据 | `ErrSnapshotMismatch` + 500 |
| 同内容 + 新 `as_of`（core 每次传 `now`） | 第二次 run 被误判串号而 500 | `as_of` 是求值坐标、**不参与身份等值比较**（用例 `TestResolve_ConsecutiveRunsWithNewAsOfBothSucceed` / `TestCache_StoreIgnoresAsOfForSameHash`）；内容变了 `data_version` 会变、hash 会变 |
| 批次漏 `visible_at` | 不可见的数据混进快照（前视） | `ingest.GatePoints` 按声明锚点逐点校验、`store.BulkInsert` 事务前再判一次；任一 offender ⇒ `ErrVisibleAtMissing` **整批拒收**（用例 `TestWriter_RejectsWholeBatchWithoutVisibleAt` / `TestETLProcess_MissingVisibleAnchorRejectsWholeBatchWithoutWriting` / PG 腿 `TestPG_BulkInsert_RejectsBatchWithoutVisibleAt`） |
| 同主键重写但内容不同 | 「同 hash 不同内容」静默出现 | `ErrContentConflict` + **整批回滚**（用例 `TestWriter_DifferentContentFailsLoudAndRollsBack` / `TestPG_BulkInsert_ConflictingContentRollsBackWholeBatch`）；同内容重写是 no-op |
| 往 B/C 集表写 | 同一张表两个可见性锚点 | `store.specFor` 复核 `schema.GateClassFor`：B/C ⇒ `ErrWriteTableNotInASet`，未知 ⇒ `ErrUnmappedDataType`；写面只开 A 集 |
| 模块凭空造一张表来写 | 写面绕过 DDL 所有权 | `SourceModule.WriteSpecs` 只能指向 `internal/schema` 已登记且在 A 集的表（挂载期 `attachWriteSpecs` 拒），启动期 `store.ValidateWriteSpecs` 再核对列与类型；未声明的新类型仍 `ErrUnmappedDataType` |
| 源把「手」当「股」交上来 | 单位口径只写在注释里，差 100 倍无人报错 | 单位门在注册期校验 `SchemaField.Unit`（`volume→share`、价格/金额→`yuan`/`usd`、比率→`percent`、计数→`count`）；换算只能走 `SourceUnit`+`Scale`+`Convert`；必填数值列未声明单位：能出网即拒（`ErrUnitUndetermined`），关闸只记 `UnitWarnings` |
| 因子读面误挂本仓 | 常驻 404 被读成「该数据集没有该因子」 | 裁-14 已撤路由；重新引入 `/factors/*` ⇒ `TestFactorRouteIsRemoved` 红（路由表与契约双向对拍） |
| 投点批次超上界 | 「无界批量」披成一次 HTTP 请求 | `assembly.MaxPointsPerRequest`（10000）+ 8 MiB 报文上限 ⇒ **整批拒收 413 `batch_too_large`**，不截断、不「写前 N 条」（用例 `TestWriteRejectsBatchAboveThePerRequestLimit` / `TestIngestPointsRejectsBatchOverTheLimitOnTheWire` / `TestIngestPointsRejectsOversizedBody`） |
| 调用方自己投 `visible_at` / `ingest_time` | 闸门拦不住自称「我可见」的批次 | 这两个字段不在投送面上：`DisallowUnknownFields` ⇒ 400 `invalid_parameter`（用例 `TestWirePointCarriesNoServerOwnedFields` / `TestIngestPointsRejectsServerOwnedFields`） |
| 换源写同一主键 | core 老语义是 `DO UPDATE` 静默覆盖；本仓是响亮失败 | 409 `content_conflict` + 整批回滚。⚠️ 这是**行为变更**，不是等价搬迁（ADR-0006「代价」）：上游修正历史数值会一直 409，直到走一次受控修正流程（`extra.overwrite=true`，ADR-0011） |
| 复权基准随取数窗口漂移 | 同一 `(symbol, trade_date)` 出现两个 `close`；扩窗补历史会改动旧价格，且 `DO NOTHING` 下补不回去 | 基准固定在 `market.adjust_baseline_changes`（ADR-0011）；用例 `TestFetchDailyOHLCV_BaselineIsPinnedAcrossWindows`；账本未装配 ⇒ 日线取数**直接失败**（不退回旧口径） |
| 基准变更后旧行写不进去 | 只能手工删行才能对齐口径 | `extra.overwrite=true` ⇒ `ON CONFLICT (pk) DO UPDATE`；PG 用例 `TestPG_BulkInsertWithOptions_OverwriteRewritesAndIsIdempotent`（重跑行数/哈希不变） |
| 写端点未接线（无 `DATABASE_URL`） | 请求打到一个不会落库的进程 | 503 `dependency_unavailable`（用例 `TestIngestPointsUnwiredFailsClosed`），与读面同一档 fail-closed |
| 挂载配置点了没注册的模块 / 模块名与 adapter 不符 | 链里少一个门却看不出来 | 启动期 `ErrModuleNotRegistered` / `ErrModuleInvalid`（用例 `TestMount_RejectsUnknownModuleNames` / `TestMount_RejectsBrokenFactories`）；`DATA_SOURCES` 非空时未列出的模块被 `SetEnabled(false)`（用例 `TestMount_OrderDisablesUnlistedModules`） |
| 按 hash 查历史身份时现算当前库 | 数据订正后旧 hash 返回新内容，两次取数不同却都叫成功 | 身份面只读登记、不现算：未登记 ⇒ 404 `dataset_identity_not_registered`；登记冲突 ⇒ 零写入（用例 `TestDatasetIdentityNotRegistered` / `TestFileIdentityRegistrySurvivesRestart` 的冲突腿） |

## 4. 不变量（可被测试钉住的）

1. 同一 `dataset_hash` 两次拉取字节一致。
2. 任何返回点满足 `visible_at <= as_of`。
3. `market` / `ingest` 无第二写者（CI 静态检查 + 评审）。
   ✅ **2026-11-10 起成立**：core 数据面写点已随 `a96d836`（2026-11-08）全部删除；core 非测试代码只剩裁决 ⑰ 的 `market.index_daily`（`tellurion:pkg/storage/index_daily.go`，不在本仓 23 表内）。点数以 grep 为准，见 `db-schema.md` §9.4。
4. connector 全部走 `ConnectorDeclaration`（漏声明被拒收）。
5. 写面幂等：同主键同内容重写 = no-op；同主键异内容 = fail-loud 且整批不落（`ON CONFLICT DO NOTHING` + 内容比对，排除 `ingest_time`）。
6. 写面只落 A 集（`visible_at` 三集合门）；B/C 集只能走各自同步腿或被明确豁免。
7. 本仓**不提供因子读面**（裁-14）：路由表里没有 `/factors/*`，因子值 / 定义一律由 core 提供。
8. 写面**有界**：单次 `POST /ingest/points` ≤ `assembly.MaxPointsPerRequest`（10000 点）且 ≤ 8 MiB 报文；超限整批拒收，不截断（`docs/dataflow.md` §2 红线的执法点）。
9. **可见时刻与入库时刻只由本仓推导**：`visible_at` 来自声明锚点（`GatePoints`），`ingest_time` 来自本进程时钟；投送面上没有这两个字段。
10. **两条入口共用一条写侧链**：HTTP 投点（`assembly.Write`）与作业管线（`assembly.Pipeline`）对同一批数据必须产出逐字段相同的 `store.Point`（用例 `TestWriteAndPipelineAgreeOnTheSameBatch`）——分叉就是本仓内部复活两个真相。
11. **复权基准全局固定**：同一 `(symbol, trade_date)` 的 qfq 价与请求窗口无关（用例 `TestFetchDailyOHLCV_BaselineIsPinnedAcrossWindows`）；改基准只能走 `baseline_date + overwrite=true`，并在 `market.adjust_baseline_changes` 留下 `previous_*` 齐全的 manual 记录（ADR-0011）。
12. **`data_version` 由内容派生**（§2「数据版本」）：同批数据两次 resolve 同值，改一行 / 改票池必变，且与时钟无关（用例 `TestDataVersion_StableAcrossResolves` / `TestDataVersion_ChangesOnRowEdit` / `TestDataVersion_ChangesOnUniverseEdit` / `TestDataVersion_NotTimeDerived`）。
13. **导出包是 PIT 且不可变**（§2「只读研究快照导出」）：身份复用六分量 + `as_of`，每行带 `visible_at`；未来行导出失败而非静默丢弃；同 `export_id` 同字节幂等、异字节必须响亮失败（用例 `TestSnapshotExport_*`）。
14. **身份对拍**（§2「dataset 身份对拍」）：`metadata.adjustment_basis` 与 `metadata.calendar_hash` 就是进 `dataset_snapshot_hash` 的两个分量，core 只搬运；resolve 回显可独立复算出逐字节相等的 hash（用例 `TestDatasetHashParity_ResolveEchoIsIdentityInput`）。
15. **新增数据源不改核心**（§2「启动期：数据源挂载」，ADR-0013）：一个源 = 一个 `SourceModule`（自实现 9 方法面 + 声明）+ 配置挂载；兜底链、闸门、ETL、去重、写面与装配逻辑不变（用例 `TestMount_NewSourceConnectsWithoutCoreChanges` / `TestMockfeed_PointsFlowThroughTheSharedPipeline`）。
16. **身份登记即事实**（§2「快照身份登记与只读身份面」）：同一 hash 的身份查询结果不随当前库内容变化；同 hash 异内容登记必须失败且零写入；未登记一律 404，不现算、不返回空对象（用例 `TestResolve_IdentityIsHistoricalFactAfterContentChange` / `TestFileIdentityRegistrySurvivesRestart` / `TestDatasetIdentityNotRegistered`）。

## 5. 与契约文档的关系

- 表结构 → `docs/db-schema.md`
- 接口形状 → `docs/api-schema.md`
- 本文件只讲**流向与顺序**，不重复字段定义。

### 5.1 跨仓死链的处置结论（2026-11-12 裁，已落地）

core `cmd/analysis/handlers_proxy.go` 曾无条件注册下列反代（`data_service.url` 缺省值 `http://data-service:8081`），但本仓路由表里没有对应端点。按**领域归属**逐条裁定，不是按「补一行最快」：

| core 对外路由 | 转发到 | 领域归属 | 结论 |
| --- | --- | --- | --- |
| `GET /api/sync/workers` | `data /api/sync/workers` | data（队列消费者在本进程） | ✅ **data 补正式读面**：`{num_workers, worker_ids, registered_types, is_running}`，运行态未注入 503 |
| `GET /api/sync/jobs/:id/progress` | `data /api/sync/jobs/{id}/progress` | data（作业状态在本进程） | ✅ **data 补正式读面**：SSE，500ms 一条，终态关闭；不存在在 SSE 头之前 404 |
| `GET /api/sync/scheduler/stats`（审计新发现） | 同上 | data（cron 在本进程） | ✅ **data 补正式读面**：`{active_schedules,total_entries,next_runs}` |
| `POST /api/screen` | `data /screen` | core（分析语义，因子/筛选） | **core 本地供数**；data 不提供该语义，`legacyREV17` 里的档位只是历史记录 |
| `GET /api/stocks/count` | `data /stocks/count` | data 已有读面可派生 | **不新增端点**：`GET /stocks` 增加 `latest_date`，count/by_status 由调用方派生 |
| `POST /api/ingest/raw` | `data /api/ingest/raw` | data 唯一写面 | data 的实际写面是 `POST /ingest/points`；**不得为一个路径名造第二个写入口**，两边对齐到同一真实路径 |
| `GET /api/factors/:factor_name` | `data /factors/:factor_name` | core（因子读面只在 core） | 维持裁-14 退役，路由不存在（不是恒 404 占位） |
| `POST /api/v1/ohlcv/bulk` | `data /api/v1/ohlcv/bulk` | data | ✅ 存在 |

本仓本次新增 3 条读面后共 **26 条路由**（`docs/api-schema.md` §1 为准）。守卫 `TestRouteTableEqualsServedPolicy` 逐条点名，漏登记策略或留幽灵路由都会红。

另：core `docs/openapi.yaml` 的 `/api/sync/{path}` 仍按旧 per-dataset 子路径（`/api/sync/stocks`、`/api/sync/ohlcv/all`、`/api/sync/fundamentals`、`/api/sync/calendar`、`/api/sync/dividends`、`/api/sync/splits`、`/api/sync/ingest/*`）描述，与本仓 X1c 的 `/api/sync/jobs|schedules` 不一致；同属待裁的跨仓契约分歧，未改动 core。
