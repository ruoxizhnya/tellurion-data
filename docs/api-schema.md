---
status: active
last-verified: 2026-12-06
verified-by: 2026-12-06 V3.0 M0 `UniverseSpec` owner 收口——新增 3 条内部研究面（`POST /internal/research/universes` 登记、`GET .../{id}/{version}` 读回、`POST .../resolve` 按 `as_of` 解析；业务 29→32、总数 31→34），新增错误码族 `unknown_field` / `unknown_enum` / `unknown_version` / `hash_mismatch` / `invalid_spec` / `invalid_as_of` / `as_of_out_of_range` / `universe_not_found` / `universe_immutable` / `hash_conflict` / `universe_integrity`；resolve 恒回 `retrospective_replay / research_only / pit_assertion=not_asserted / pit_eligible=false`，缺 listing 数据 ⇒ `status=incomplete` + 逐票 `unavailable`（200），不默认放行；此前：2026-12-01 `DATA-V2-DATASET-IDENTITY-READ` 收口——新增 `GET /datasets/{hash}/identity`（业务 28→29、总数 30→31，`TestRouteTableEqualsServedPolicy` 逐条点名 31）、错误码 `dataset_identity_not_registered`、`TestAllDataRoutesFailClosedWhenDependencyUnavailable` 覆盖 29 条业务路由的 503 形态；此前：2026-11-30 `DATA-V2-DATASET-HASH-PARITY`（路线 B：resolve 回显的 `adjustment_basis` / `calendar_hash` 即身份分量 + 对拍用例）与 `DATA-V2-RESOLVE-AUTH`（未登记 200 + 空串；401 稳定码 `unauthenticated`）；此前：2026-11-30 `DATA-V2-READONLY-SNAPSHOT-EXPORT` 收口——新增 `GET /datasets/{hash}/export`（业务 27→28、总数 29→30，`TestRouteTableEqualsServedPolicy` 逐条点名 30）、两个错误码 `export_pit_violation` / `export_conflict`、`TestAllDataRoutesFailClosedWhenDependencyUnavailable` 覆盖 28 条业务路由的 503 形态；此前：代码-文档对齐审计 —— 29 条路由（27 业务 + 2 探针）逐条核对（2026-11-12 补证据归档面 3 条：`POST /api/ingest/raw`、`GET /api/evidence[/{content_hash}]`；同日 `X-PROBE-NAMING` 增 `/healthz` 规范名、`/health` 改过渡弃用别名，并于当日收尾**摘除别名**〔core 消费者清零 + core e2e 复验通过〕，路由总数 29→28；其后 `DATA-LISTING-WINDOWS` 落 `GET /api/v1/stocks/listing-windows`，2026-11-13 `DATA-ROUTE-COUNT-CLARIFY` 实测回 29 并统一计数口径，见 §1.1）；传输/调度归属与哨兵坐标按 `a96d836`（2026-11-08）后的代码订正；G1/G2/G4 真库腿状态与归档台账对齐；2026-11-12 `X-LOW-CLEANUP` 登记「分页口径不一致」后，同日 `DATA-PAGINATION-ALIGN` 收口：`/api/sync/jobs` 补 `offset` 与 `limit`/`offset` 回显，坏值一律 400 分表，`ORDER BY created_at DESC, id DESC`，真 PG 分页不重不漏实证
---

# API Schema — tellurion-data

> **实现状态（2026-10-25 更新，QT-40 H4 ②）**：读面 `GET /datasets/resolve` 与 `GET /datasets/{hash}` 已落地；**写面第一条 `POST /ingest/points` 同日落地**（`internal/httpapi/server.go` handler + `internal/assembly` 装配层 + `cmd/dataservice` 接线）。装配开关：`DATABASE_URL`（DSN）、`DATA_MARKET_SCHEMA`（compose 出厂值 `market`；设空串回落 `public`，仅作兼容保留，**不是搬迁开关**——本机实例的物理搬迁已于 2026-11-10 执行）；DSN 为空 ⇒ 读面与写面都 fail-closed 503（`/healthz` 常绿）。`/factors/{name}@{hash}` **已于裁-14 撤掉**（路由不存在，不是恒 404 占位）：因子读面只在 core。同 hash 两次拉取逐位一致已由 wire 级测试钉住（`server_test.go` `TestSnapshotSameHashReturnsByteIdenticalBody`）。
>
> ⚠️ **写端点已于 2026-11-07 晚在真 PG 上跑过**（便携 PostgreSQL 16.2 @ 55432，`DATA_MARKET_SCHEMA=market`）：同内容两次 `200 {"received":1,"persisted":1,"skipped":0}`；同主键改内容 → `409 content_conflict`；空库/停库时 `503 dependency_unavailable`。此前只有替身 Exec 的测试腿；真库门禁现在由 `internal/store` 的 `DATABASE_URL`-gated PG 套件 + 这次真二进制演练共同覆盖。
>
> ✅ **G3 只读兼容面已于 2026-11-10 在真 PG 上端到端跑通**（PostgreSQL 16.15 @ 5432，测试库 `tellurion_data_test`，空 `JWT_SECRET` 回环开放）：6 条端点全部返回预期形状（含 `/stocks/{symbol}` 404、bulk 未知票 `ohlcv: []` 不影响整体 200）；`stocks` 的 HTTP 回执与同库直读 SQL **md5 完全一致 `40f25781e835b1ff1e2d0e8d6a729fe5`**（2 行），`ohlcv` 行数/`sum(close)=21.2`/`sum(volume)=3469134` 双侧一致。证据与命令见 `docs/TASKS.md` `SVC-DATA-G3` 施工记录。（`GET /fundamental/{symbol}` 已于 2026-11-12 删除，见下方归属裁决。）

> ✅ **证据归档面已于 2026-11-12 落地（ADR-0010）**：`ingest.raw` 的唯一写者与读面都在本仓。写面 `POST /api/ingest/raw`（原始报文 → 脱敏 → 内容哈希 → 落库），读面 `GET /api/evidence/{content_hash}`（单条，不存在 404 `evidence_not_found`）与 `GET /api/evidence?source=&dataset=&limit=&offset=`（最近 N 条，`limit` 上限 100）。core 只保留 `GET /api/evidence/{content_hash}` 反代（登记为本仓入口，不标 `x-served-by`——core 合同测试里该标记表示「本仓无此路由」），不持有第二份证据存储。**不做回放**：设计原文只要求「按内容哈希查阅一条不可变归档」。
>
> **契约地位**：HTTP，对外唯一数据面。**aggregator 是唯一读入口**，connector 与存储不直接对外；写面两条：`POST /ingest/points`（有界批次）与 `POST /api/ingest/raw`（单条原始报文，8 MiB 上限），两者都只接受有界输入。
> 本文件是**本仓对外接口的唯一真相源**。代码与它不一致时，先判断谁错：契约错 → 改本文 + 立 ADR；实现错 → 改代码。
> 跨仓消费方（core / agent / ui / 其他服务）按本文件编码，**不读本仓实现**。
> **鉴权（2026-10-25 已接线，ADR-0005）**：机制在 kit `v0.1.4` 的 `auth/httpadapter`（2026-10-25 引入 `v0.1.1`，同日随 kit `KT-11` 升 `v0.1.4`——`v0.1.1` 会把 `sub=service:<repo>` 的非数字 subject 当场 401，服务间调用走不到策略表），策略表在本仓
> `internal/httpapi/policy.go`。`/healthz` 与 `/readyz` 公开；数据面读端点接受 `service`（服务间调用，裁-17）或
> `viewer` 及以上（any-of 写全，不是层级）；**`POST /ingest/points` 只接受 `service` / `admin`**；**`POST /api/ingest/raw` 沿用 REV-17 的 `trader` / `admin`（迁移不重拍角色），`GET /api/evidence[/{content_hash}]` = `service` + viewer / trader / admin**；`/api/sync/*` 写端点沿用 REV-17 档位（作业创建/取消/重试与 `schedules/{id}/run` = `trader` / `admin`，排程增删改/切换 = `admin`）。**全部端点**
> fail-closed：未装配 Authorizer → 503，无凭证 / 坏 token → 401，越权 → 403。
> **鉴权三态（2026-11-12）**：① 有 `JWT_SECRET` ⇒ 全闸；② 无 secret + 回环绑定 + 未显式声明 ⇒ 进程可起，**读面公开、写面一律 503 `auth_unavailable`**；③ 无 secret + 逐字 `AUTH_INSECURE_EXPOSURE=loopback-published` ⇒ 任意绑定全放行，启动 WARN 同时点名「写面无鉴权」与**实际**绑定地址（非回环时标注「已对外暴露」）；未知声明值 ⇒ 拒绝启动。**非回环绑定 + 无声明 ⇒ 拒绝启动**（与其余五仓同口径）。`deploy/compose.yaml` 不再内置 `JWT_SECRET` 默认值；其容器绑 `0.0.0.0`，缺 secret 且未声明即拒启。

## 1. 接口面

> 逐个端点的**参数语义、错误映射、幂等与版本策略**在 `tellurion:docs/design/qt-decoupling/data-service-contract-and-ownership.md` §4.1 C 组（M8 接口对表，2026-10-21）。正式 schema 名义上落 core `docs/openapi.yaml`（QT-50 ③-③），**本文件不复制 openapi**。⚠️ 2026-11-11 审计发现该 openapi 的 `/api/sync/{path}` 仍按**旧 per-dataset 子路径**（`/api/sync/stocks`、`/api/sync/ohlcv/all`、`/api/sync/ingest/*`…）描述，与 X1c 落地的 `/api/sync/jobs|schedules` 不一致——属待裁的跨仓边，见 `dataflow.md` §5.1。

| 方法 | 路径 | 用途 |
|---|---|---|
| GET | `/datasets/resolve?universe=&index_code=&from=&to=&freq=&adjustment=&as_of=` | 解析票池 + 窗口 + 频率 + 复权口径 + 可见时点 ⇒ `{dataset_hash, metadata, pit_eligible, identity?}`（`metadata` 回显六分量；`pit_eligible` = 票池能否按 `as_of` 可还原地重建：显式 `symbols` 为 `true`；指数/别名与 `/index/{code}/constituents` 同一判据 —— 该指数已有派生区间且 `as_of ∈ [history_from, today]`，否则 `false`，见 `db-schema.md` §9.6）。`metadata.data_version` 的形状与稳定性语义见 `dataflow.md` §2「数据版本」：`<freq>:<水位>+n=<全表行数>#c=<16hex 内容指纹>`。**身份对拍（DATA-V2-DATASET-HASH-PARITY，路线 B，2026-11-30）**：`metadata.adjustment_basis`（裸口径，如 `qfq`，不带锚点后缀）与 `metadata.calendar_hash`（由真正参与 hash 的交易日轴算出）就是 core 填进 `dataset_snapshot_hash` 的那两个分量，core 只搬运不重算；判据 `TestDatasetHashParity_ResolveEchoIsIdentityInput`。**未登记版本** ⇒ 200 + `metadata.data_version: ""`（不是 401/404/409）；401 只表达凭证问题（`code:"unauthenticated"`），见 §1.1 错误码闭合表 |
| GET | `/datasets/{hash}` | 按 hash 取数据（同一 hash 两次结果必须**字节一致**） |
| GET | `/datasets/{hash}/export[?format=json]` | **只读研究快照导出**（2026-11-30，ADR-042 D1/D6/D7/D10）：按 hash 取回已物化数据集 ⇒ 逐行验 `visible_at <= as_of` ⇒ 回**确定性 JSON 包**（`{export_id, dataset_hash, format, as_of, data_version_registered, metadata, bars}`，每行带 `visible_at`），响应头 `X-Export-Id`（存储坐标，由 hash+as_of+格式派生）与 `X-Export-SHA256`（包字节指纹，同请求两次必须相等）。未来行 / 缺 `visible_at` ⇒ 500 `export_pit_violation`（不静默丢弃）；同 `export_id` 异字节 ⇒ 500 `export_conflict`（不覆盖）；`format` 未知 ⇒ 400 `invalid_parameter`。未装对象存储时**流式返回、服务端零落盘**；装了则额外落一份不可变副本（未被引用 7 天回收，被引用随引用 run）。语义见 `dataflow.md` §2「只读研究快照导出」 |
| GET | `/datasets/{hash}/identity` | **快照身份只读面**（2026-12-01，ADR-043 D3/T2，`DATA-V2-DATASET-IDENTITY-READ`）：按 hash 查**当时登记**的身份 ⇒ `{identity{dataset_snapshot_hash, data_version, components, sampling{rows,symbols,digest}}, data_version_registered, as_of, resolved_at, pit_eligible}`。`resolved_at` = **首次**可见时刻；同 hash 重复 resolve 不推后。未登记（从未 resolve 过，或当时 `data_version` 为空）⇒ 404 `dataset_identity_not_registered`；**不现算当前库**（数据订正后旧 hash 不可复算，现算的不是历史身份）。`data_version_registered=false` ⇒ 该版本不是登记形状，禁复用、禁声明重放一致。不返回 bar、不新建 Manifest。跨重启可查需设 `DATA_DATASET_IDENTITY_DIR`（追加式 JSONL 轻量索引）；未设 = 进程内登记，重启后 404。语义见 `dataflow.md` §2「快照身份登记与只读身份面」 |
| POST | `/ingest/points` | **写面**：投送一批**已归一**的点位（`{data_type, points[]}`）⇒ 闸门 + 去重 + A 集门 + 内容比对落库；返回 `{data_type, received, persisted, skipped}` |
| POST | `/api/ingest/raw` | **证据写面（单写者）**：`{source, dataset, key, as_of?, payload, content_hash?}` ⇒ 脱敏 → 规范化 → sha256 → `ingest.raw`；201 返回完整 `RawIngest`（含 `content_hash`）。同 hash 同内容幂等，同 hash 异内容 500 |
| GET | `/api/evidence/{content_hash}` | **证据读面**：按 64 位小写 hex 取一条 `RawIngest`；格式非法 400 `invalid_parameter`，不存在 404 `evidence_not_found` |
| GET | `/api/evidence[?source=&dataset=&limit=&offset=]` | **证据读面（列表）**：按 `fetched_at` 倒序 ⇒ `{items:[RawIngest], limit, offset}`；`limit` 缺省 20、上限 100，越界 400 |
| GET | `/ohlcv/{symbol}?start_date=YYYYMMDD&end_date=YYYYMMDD` | **G3 只读兼容**（core 旧读链）：日线 ⇒ `{ohlcv:[OHLCV]}` |
| GET | `/declared/{data_type}?start_date=&end_date=&as_of=` | **声明驱动读面**（2026-12-01，`DATA-READ-SPEC-REGISTRY`，ADR-0016 第 6 条）：按模块在挂载期声明的读面形状读**任意已声明的新 data_type** ⇒ `{data_type, columns, rows[], dropped_by_pit, as_of, pit_rule}`。表名/列集/排序键全部来自声明（列集派生自 `WriteSpec`，只额外声明区间列与可见时间锚点），请求**只能**选 `data_type` 与时间窗，不能指定表或列。口径：`rows` 是原始表行，**NULL 原样出 `null`**（不 `COALESCE`、不折 0）；PIT 只按声明的锚点筛，被挡下的行（可见时刻缺失或晚于 `as_of`）计入 `dropped_by_pit`，不许当成「该区间没有数据」；`as_of` 必填（RFC3339），零值即 400；未声明读面形状的 `data_type` ⇒ 404 `data_type_not_declared`（不是 200 空数组）。三个时间参数均为 RFC3339。**不解释列语义**（单位/复权/频率）、不重采样、不跨表联查——要做这些仍须改 `internal/serving` |

| GET | `/stocks[?exchange=]` | **G3 只读兼容**：股票列表 ⇒ `{stocks:[Stock], latest_date}`；`latest_date` = 库内日线最新交易日（`YYYY-MM-DD`，空库为 `null`）。core 的 `/api/stocks/count` 由它派生，**不新增 count 端点**（2026-11-12 裁） |
| GET | `/index/{code}/constituents[?date=YYYYMMDD][&history=1]` | **G3 只读兼容 + 时点区间**：默认返回该 as_of 生效的成分（`[in_date, out_date)` 半开，缺省 = 今天）⇒ `{constituents:[IndexConstituent], as_of, pit_eligible, history_from?, usage}`；`?history=1` 返回该指数**全部区间行**（不按 as_of 过滤）⇒ `{constituents:[IndexConstituent], pit_eligible, history_from?, usage}`。`pit_eligible` 按数据自报：默认模式 = 该指数已有派生区间 且 `as_of ∈ [history_from, today]`；历史模式 = 是否已有派生区间。粒度是**月末快照**（月内进出不可见，见 `db-schema.md` §9.6）。`weight` 的 `0` **只表示「源端未披露」**——写面拒收真实 `0`（`ErrZeroIndexWeight`），所以库里的 `weight` 永不等于 0，读面 `COALESCE(weight, 0)` 的 `0 ⇔ 未知` 是总编码（ADR-0015；契约类型指针化前无法表达第三态） |
| GET | `/api/v1/trading/calendar?start=YYYY-MM-DD&end=YYYY-MM-DD` | **G3 只读兼容**：交易日轴 ⇒ `{trading_days:["YYYY-MM-DD"]}` |
| GET | `/api/v1/stocks/{symbol}` | **G3 只读兼容**：单只股票 ⇒ `{stock: Stock}`；无该票 404 `not_found` |
| GET | `/api/v1/stocks/listing-windows[?trade_date=YYYY-MM-DD]` | **G3 只读兼容（2026-11-12，台账 `CORE-LISTING-SEED-UNWIRED`）**：上市/退市窗口 ⇒ `{as_of, trade_date, count, windows:{symbol:{list_date, delist_date, delisted, status}}}`。不带 `trade_date` = 全市场（**含已退市票**，供 core `SetListingWindows` 一次注入）；带 `trade_date` = 只返回当日仍在市的票（`list_date <= trade_date <= delist_date`，退市日当天仍算在市）。日期一律 `YYYY-MM-DD`，`list_date:null` = 上市日未知（不做左端过滤），`delist_date:null` = 尚未退市。`trade_date` 也接受 `YYYYMMDD`，其它格式 400 `invalid_parameter` |
| POST | `/api/v1/ohlcv/bulk` | **G3 只读兼容**（只读 POST，请求体只承载查询参数）：批量日线 ⇒ `{results:[{symbol,ohlcv,error?}]}`；逐票错误不整体失败 |
| POST | `/internal/research/universes` | **V3 M0 研究登记面（内部写）**：`{UniverseSpec}`（contracts/research 形状，含 `content_hash`）⇒ 严格解码 + 契约校验 + canonical/hash 重算；201 新建 / 200 幂等命中 / 409 不可变或 hash 冲突 / 400 形状或 hash 不符。详见 §1.3 |
| GET | `/internal/research/universes/{id}/{version}` | **V3 M0 研究读回**：按 `(universe_id, version)` 读回已登记 spec ⇒ `{universe_id, version, content_hash, canonical, registration_mode, evidence_eligibility, pit_assertion, created_at}`；读面重算 canonical/hash，库内不一致 ⇒ 500 `universe_integrity`；不存在 ⇒ 404 `universe_not_found`。详见 §1.3 |
| POST | `/internal/research/universes/{id}/{version}/resolve` | **V3 M0 研究解析（只读 POST）**：`{"as_of":"YYYY-MM-DD"}` ⇒ `{universe_id, version, content_hash, as_of, effective_start, effective_end, membership_rule, pit_assertion, pit_eligible, registration_mode, evidence_eligibility, status, symbols[], members[], unavailable_count}`。显式 symbols 永不置 PIT 合格；缺 listing 数据 ⇒ 200 `status=incomplete` + 逐票 `unavailable`（不是 4xx、不是空票池成功）。详见 §1.3 |
| POST | `/api/sync/jobs` | **作业层**：`{job_type, params, max_retries?}` ⇒ 202 `{job}`；`job_type` = data_type，或参考数据保留字面值 `stocks` / `trading_calendar` / `index_constituents` / `index_constituents_history` / `fundamentals` / `daily_basic`；点位管线用 `FetchRequestFromParams` 的同一套解析（symbols / 日期 / inverted window 校验），`index_constituents` 只要求 `index_code`（`start_date/end_date` 缺省为 `Now` 往前 120 天），`index_constituents_history` 要求 `index_code` + `start_date` + `end_date` 全给。**点位作业必须显式给范围**：`symbols` 非空，或 `start_date` / `end_date` 至少一个；空 `params`（`{}`）不解释成「全市场 + 适配器默认窗口」，直接 400 `invalid_parameter`（2026-11-12：此前空参数会跑出 0 行并记 succeeded，库里留下 0/0 假成功） |
| GET | `/api/sync/jobs[?status=&job_type=&limit=&offset=]` | **作业层**：`{jobs:[Job], limit, offset}`（倒序 `created_at DESC, id DESC`；`limit` 缺省 50 / 上限 200，`offset` 缺省 0；坏值 400 `invalid_parameter`，见下方分页表；`status` ∈ pending/running/succeeded/failed/cancelled） |
| GET | `/api/sync/jobs/{id}` | **作业层**：单条作业；不存在 404 `job_not_found` |
| GET | `/api/sync/jobs/{id}/progress` | **作业层 SSE**：连上先重放当前 Job 快照，此后每 500ms 推一条 `data: {Job}`，终态（succeeded/failed/cancelled）推完即关；不存在 ⇒ 在 SSE 头写出**之前** 404 `job_not_found` |
| GET | `/api/sync/workers` | **作业层自省**：`{num_workers, worker_ids, registered_types, is_running}`；`registered_types` = 注册表声明的 data_type（即可接的 `job_type`）；运行态未注入 ⇒ 503 |
| GET | `/api/sync/scheduler/stats` | **作业层自省**：`{active_schedules, total_entries, next_runs:[{schedule_id,name,next_run}]}`；`total_entries` = 已激活且已算出 `next_run_at` 的排程数，`next_runs` 最多 10 条 |
| POST | `/api/sync/jobs/{id}/cancel` | **作业层**：只对 pending/running 生效；终态 409 `job_not_cancellable` |
| POST | `/api/sync/jobs/{id}/retry` | **作业层**：只对 failed/cancelled 生效（回到 pending、`retry_count+1`）；其余 409 `job_not_retryable` |
| POST | `/api/sync/schedules` | **排程**：`{name, job_type, cron_expression, params, is_active}` ⇒ 201；**`is_active` 未给即 false**（不主动跑生产取数），`next_run_at` 仅在激活时计算 |
| GET | `/api/sync/schedules` | **排程**：`{schedules:[Schedule]}` |
| PUT | `/api/sync/schedules/{id}` | **排程**：整体覆盖（含 `is_active`），重算 `next_run_at` |
| DELETE | `/api/sync/schedules/{id}` | **排程**：204；不存在 404 `schedule_not_found` |
| POST | `/api/sync/schedules/{id}/toggle` | **排程**：翻转 `is_active`；激活时从当前时刻推进 `next_run_at` |
| POST | `/api/sync/schedules/{id}/run` | **排程**：立即入队一次（不改 `next_run_at`）⇒ 202 `{job_id, next_run_at}` |

> **两个列表端点的分页口径（2026-11-12 统一，`DATA-PAGINATION-ALIGN`）**：`GET /api/evidence` 与 `GET /api/sync/jobs` 现在同一套——`limit + offset`。`/api/sync/jobs` 的 `jobs` 字段名与元素形状**不变**，新增 `limit` / `offset` 两个**回显**字段（加法）。排序固定为 `created_at DESC, id DESC`：`created_at` 允许并列，`id` 是稳定 tie-breaker，保证 offset 翻页不重不漏（只按 `created_at` 排序时并列行顺序不稳定，会重复/漏行）。
>
> | 入参（`/api/sync/jobs`） | 取值 | 结果 |
> |---|---|---|
> | `limit` | 缺省 / 空 | 200，按 50 处理并回显 `"limit":50` |
> | `limit` | `1..200` | 200，回显实际值 |
> | `limit` | `0` / 负数 | **400** `{"error":{"code":"invalid_parameter","message":"serving: invalid parameter: limit must be >= 1"}}` |
> | `limit` | `>200` | **400** `{"error":{"code":"invalid_parameter","message":"serving: invalid parameter: limit must be <= 200"}}` |
> | `limit` | 非整数（`abc` / `1.5`） | **400** `…: limit must be an integer` |
> | `offset` | 缺省 / 空 | 200，按 0 处理并回显 `"offset":0` |
> | `offset` | `>=0` | 200；超过末页返回 `"jobs":[]` |
> | `offset` | 负数 | **400** `…: offset must be >= 0` |
> | `offset` | 非整数 | **400** `…: offset must be an integer` |
>
> **不静默回退**：坏值一律 400，点名参数与边界，不按默认值处理——静默回退会把「翻页翻丢了」伪装成正常结果。`/api/evidence` 的规则同形（边界是缺省 20 / 上限 100 / offset 0）。**不引入 cursor**：两个端点都只服务「最近 N 条」查看，`sync_jobs.created_at` 无唯一性，keyset 需 `(created_at, id)` 复合游标，成本高于当前需求；出现全量遍历 / 审计导出 / 深翻页消费者时另立单（重开条件见 `docs/TASKS.md` 归档 `DATA-PAGINATION-ALIGN`）。

> **`job_type` 的六个保留字面值（2026-11-10 ADR-0008；`index_constituents` 2026-11-12 补；`index_constituents_history` 2026-11-30 补；`fundamentals` / `daily_basic` 2026-11-12 补，ADR-0012）**：除 data_type 外，`stocks`、`trading_calendar`、`index_constituents`、`index_constituents_history`、`fundamentals`、`daily_basic` 是**参考数据作业**，走 `ReferenceRunner` 的写腿（`market.stocks` / `market.trading_calendar` / `market.index_constituents` / `market.stock_fundamentals` / `market.daily_basic`），**不经过**点位闸门与 `FetchRequestFromParams` 的 data_type 校验。`fundamentals` / `daily_basic` 与 data_type 同名，但**参考腿优先**：点位管线永远拿不到它们。`daily_basic` 原本的 B 集活跃度写面本就挂起（`market_activity` 被 `writeExcludedTypes` 拒绝），不存在两条腿抢同一字面值的活跃路径。
> - `stocks`：`params` 可给 `exchange`（空 = 全市场）、`list_status`（空 = `L` 上市中；退市要单独跑 `D`）。
> - `trading_calendar`：`params` 可给 `exchange`（空 = `SSE`）、`start_date` / `end_date`（空 = 当年；需要历史必须显式给区间）。
> - `index_constituents`：`params` 必须给 `index_code`（如 `000300.SH`），`start_date` / `end_date` 空 = `Now` 往前 120 天；只取**最新一期快照**并按快照日**增量推进**（新进插入、调出补 `out_date`、存量更新权重；同期重放幂等，口径见 `db-schema.md` §9.6）。日常同步用它，不要拿它回填历史。
> - `index_constituents_history`：`params` 必须给 `index_code` + `start_date` / `end_date`（三者缺一即 400 `invalid_parameter`；不给默认窗口）。取区间内**全部月末快照**，按相邻两期差分出 `in_date/out_date` 区间后**整指数整段替换**（重跑幂等、不碰其他指数）。空过去自然月或单次请求打满 7000 行都判失败（不静默少数据）。`fetched` = 派生区间行数，`persisted` = 实际写入行数。
> - **可缺失字段（contracts v0.17.0 / CONTRACTS-REQ-02，2026-12-01 升 pin）**：`/stocks` 的 `market_cap` 与 `/index/{code}/constituents` 的 `out_date` 是**可缺失**的 —— 拿不到时**键不出现**（`omitempty`），不是 `0`、也不是 `0001-01-01`。消费方必须按「缺键 = 未知」处理：把 `market_cap` 缺失读成 0 会污染加权计算（AD-7），把 `out_date` 缺失读成零时刻等于「已于公元 1 年调出」（AD-11）。本仓口径：写面 `nil` → SQL NULL、显式 `0` 原样写 `0`；读面 `NULL` → `nil`（不 COALESCE 成 0、不折成零时刻）。真库往返判据：`TestReferenceWriter_PG_ReferenceNullabilityRoundTrip`；参数形状：`TestReferenceWriter_UpsertStocksDistinguishesNilAndZeroMarketCap`。
> - **可缺失字段（contracts v0.20.0 / `DATA-OHLCV-NULLABLE-FIELDS`，2026-12-01 升 pin）**：`/ohlcv` 的 `turnover` / `trade_days` 是**可缺失**的 —— 源端未披露时**键不出现**（`omitempty`），不是 `0`。消费方必须按「缺键 = 未知」处理：把 `nil` 当 0 参与加权/成交额计算，就是凭空发明一个观测。本仓口径：写面缺键 → SQL NULL、显式 `0` 原样写 `0`；读面 `NULL` → `nil`，**禁止** `COALESCE(turnover, 0)`。判据：`TestAcceptance_UndisclosedTurnoverLandsAsNullAndReadsBackAsNil`（真库 + HTTP 缺键）。
> - `fundamentals`：`params` 必须给 `symbols`（非空数组）与 `start_date` / `end_date`（**报告期**截止日，如 `2020-01-01`..`2025-12-31`），缺一即 400 `invalid_parameter`，`end_date < start_date` 同样 400。取 Tushare `fina_indicator` 一次拉全每个报告期；`ann_date` 原样保留（PIT 判据），源端没给的字段落 `NULL`（**不折成 0**）；该接口**不提供 `pe/pb/ps`**，这三列恒 `NULL`（估值由 `daily_basic` 作业落到 `market.daily_basic`，粒度是每个交易日一个截面值，不往本表塞）。`fetched` = 源端记录数之和（同一报告期的更正记录会重复计数），`persisted` = upsert **执行次数**之和；实际行数以按主键去重后的库内 `count(*)` 为准（2026-11-12 实测：22 只票各 24 期，`fetched`/`persisted` 合计各 841，库内 528 行）。
> - 结果里的 `source` / `fetched` / `persisted` 与点位作业同形；无 `TUSHARE_TOKEN` 时这五类作业以 `misconfigured` 失败（不会静默写 0 行）。
> - `daily_basic`：`params` 必须给 `symbols`（非空数组）与 `start_date` / `end_date`（**交易日**区间，如 `2024-01-01`..`2025-12-31`），缺一即 400 `invalid_parameter`，`end_date < start_date` 同样 400。逐票取 Tushare `daily_basic` 的估值列（`pe` / `pe_ttm` / `pb` / `ps` / `ps_ttm` / `dv_ratio` / `total_mv` / `circ_mv`），按 `(ts_code, trade_date)` upsert；源端没给的字段落 `NULL`（**不折成 0**）。`total_mv` / `circ_mv` 的源端单位是**万元**。`fetched` = 本次拉回行数之和，`persisted` = upsert **执行次数**之和；每票每交易日唯一，正常源端下两者应相等，实际行数以库内 `count(*)` 为准（2026-11-12 实测见台账 `DATA-DAILY-BASIC-VALUATION`）。

> **空参数 no-op 不再入队（2026-11-12）**：点位作业的「范围」在**入队期**校验（`syncjob.ValidateJobScope`，`POST /api/sync/jobs` 与排程创建/更新共用）：`symbols` 非空，或 `start_date` / `end_date` 至少一个，否则 400 `invalid_parameter`。调度 tick 遇到库里遗留的无范围排程只记日志并跳过，不建作业。参考数据六字面值不套这条规则（各自的范围校验在 `ReferenceRunner`）。

> **点位作业的写面开关（`params.extra`，2026-11-12，ADR-0011）**：
> - `extra.overwrite`（布尔，缺省 `false`）：`true` 时写面用 `ON CONFLICT (pk) DO UPDATE` **覆盖**同主键旧行，用于复权基准变更后的重算；`false` 保持「同内容 no-op / 异内容 `ErrContentConflict` 整批回滚」。类型不是布尔 ⇒ 400 `invalid_parameter`。
> - `extra.baseline_date`（`YYYY-MM-DD` 或 `YYYYMMDD`）：日线作业的**人工改复权基准**。必须同时给 `extra.overwrite=true`，且只允许 `job_type=ohlcv_daily`，否则 400 `invalid_parameter`（改基准会重写历史行，没有覆盖授权必然撞冲突回滚）。基准日当天必须查得到 `adj_factor`，查不到同样 400。变更会向 `market.adjust_baseline_changes` 追加一条 `reason=manual`、`previous_date/previous_factor` 齐全的记录；同一基准重放不追加（幂等）。
> - 复权基准本身**全局固定**（首次入库建的基准，或账本里的最新记录），不随 `start_date/end_date` 漂移——同一 `(symbol, trade_date)` 在任意窗口下 `close` 相同。定义与变更流程见 `docs/dataflow.md` §2.3 与 `docs/adr/0011-复权基准全局化与覆盖重算.md`。

> **`Job` 的计数三列（2026-11-12）**：`total_items` = `fetched`；`processed_items` = `persisted + skipped`；成功终态 `failed_items` = 0。三列随结案（`FinishJob`）与 `result` 一起落库，**运行中不逐条更新**——因此队列渲染的 `processed/total` 在作业到达终态前可能仍是 `0/0`；要实时进度看 `GET /api/sync/jobs/{id}/progress`（SSE）的 `progress_percent`。旧实现从未给这三列赋值，导致成功作业也显示 `0/0`。


内部链路（不对外）：`connector` → `Normalizer` → `ValidatePoints` → **`GatePoints`（visible_at 整批门）** → `Deduplicate` → `BulkInsert`（A 集表；同内容 no-op / 异内容整批回滚）。`POST /ingest/points` 走的是**同一条链的后半段**（从 `ValidatePoints` 起），投影与次序在 `internal/assembly`——两条入口共享一条链，不是两份实现（ADR-0006）。

> **`POST /ingest/points` 的三条硬规矩**（都在 `internal/assembly`，handler 只做编码与分诊）：
> 1. **`visible_at` 与 `ingest_time` 不接受投送**。请求体里出现这两个字段 ⇒ 解码失败 400 `invalid_parameter`（`DisallowUnknownFields`），不是「忽略」。被忽略的字段会让调用方以为自己指定的可见时刻生效了——那比 400 坏得多。可见时刻只由该 data_type 的**声明锚点**推导，入库时刻只由本进程时钟填。
> 2. **有界**：`assembly.MaxPointsPerRequest = 10000` 点 / 请求体 8 MiB。这是 `docs/dataflow.md` §2「同步 HTTP 端点不得承载无界批量」那条红线的落地。超限**整批拒收** 413，不写前 N 条，也不静默截断。
> 3. **`source` 必填**：来源是行内容的一部分（写面对「同主键换源」是响亮拒收），空白来源等于放弃那条判定。
>
> 数字载荷以 `json.Number` 解码后交给写面（`UseNumber`），不在 HTTP 层折成 `float64`。

> **证据归档面（2026-11-12，ADR-0010）三条口径**：
> 1. **内容寻址与不可变**：`content_hash` = 脱敏后 payload 的规范化 JSON（`UseNumber` 解码 → `json.Marshal`，map 键排序）的 sha256 小写 hex。先脱敏再哈希，保证「引用的哈希」与「库里能读到的内容」一致。同 hash 重复写是 no-op；同 hash 异内容 500（不覆盖）。
> 2. **落库前脱敏**：键名归一（小写、去 `-`/`_`）命中 `token / accesstoken / refreshtoken / secret / clientsecret / password / passwd / apikey / authorization / cookie / setcookie / credential / credentials / session / sessionid / privatekey` 的值替换为 `"[REDACTED]"`；嵌套对象与数组递归处理。规则在 `internal/evidence`，同步口径见 `docs/db-schema.md` §9.5。
> 3. **保留期**：默认 365 天，`EVIDENCE_RETENTION_DAYS` 可覆盖；0 / 负数 / 非整数在**启动期拒起**。清理按 `fetched_at < now-Nd`，启动后立即一次、此后每 24h 一次。
> 请求体额外字段一律 400（`DisallowUnknownFields`）；`fetched_at` 由服务端填，不接受投送。

> **实现状态（2026-10-25，裁-14 落账）**：
> - `/datasets/resolve`、`/datasets/{hash}`：已实现（`internal/httpapi` + `internal/serving`）。
> - `/factors/{name}@{hash}`：**已撤掉**（裁-14，2026-10-25）。路由表里不存在它 ⇒ ServeMux 默认 404；不再有 `factor_not_found` 文案。原因：生产方与读端点都在 core（`pkg/data/factor_formula.go` / `factor_equitydeep.go` → `SaveFactorCacheBatch`；读面 `cmd/data/handlers_factor.go`），SPEC 把 C 类派生计算列为本仓非目标；常驻 404 比没有路由更坏——调用方会把 404 读成「该数据集没有该因子」。**因子读面明确由 core 提供**。上移触发条件（任一成立再启动整体迁移）：① C 类生产需要横向扩容；② 出现第二个不接受 core API 的消费方。
> - `POST /ingest/points`：已实现（H4 ②，2026-10-25）。**调用方今天只有 core 的两条作业**（`capital_flow` / `top_list`，见 ADR-0006）。**同步作业层已于 X1c（2026-11-10，裁决 B）迁入本仓**：`/api/sync/jobs` + `/api/sync/schedules` 共 11 条端点，由本进程内 Worker（2s 轮询）与 Scheduler（30s 扫 due）执行取数链；`POST /ingest/points` 仍是「别人取数、本仓落库」的接缝，两者共用同一条 `register → fetch → gate → dedup → bulk insert`。
> - **证据归档面（2026-11-12，ADR-0010）**：`POST /api/ingest/raw` + `GET /api/evidence[/{content_hash}]` 已实现（`internal/httpapi/evidence.go` + `internal/evidence` + `internal/store/evidence.go`）。`ingest.raw` 从「零写者」移入有写者表（`docs/db-schema.md` §9.1）；core 只保留 `GET /api/evidence/{content_hash}` 反代，**不持有第二份证据存储**。回放能力不在本次范围（设计原文只要求可查阅归档）。
> - **作业层语义（X1c，2026-11-10）**：状态只有 `pending / running / succeeded / failed / cancelled`五档；`job_type` 取 data_type，或参考数据保留字面值 `stocks` / `trading_calendar` / `index_constituents`（见上一条，不设第二套命名空间）；失败原因写 `error_message`（截断 4000 字符）并在 `GET /api/sync/jobs/{id}` 可见；`result` 是 `{data_type, source, fetched, persisted, skipped, duration_ms}`。**worker 不自动重试**——失败即终态，重排是显式 `POST .../retry`。`TUSHARE_TOKEN` 为空时传输未装，作业会在行上响亮失败（`all adapters for <type> are disabled`），不会静默写 0 行。
> - **G3 只读兼容面（2026-11-10）**：上述 6 条已实现（`internal/httpapi/legacy_read.go` + `serving.LegacyReader` + `internal/store/reference.go`）。它们只按表读、按 core 旧字段名编码，**不带 `as_of`/`dataset_hash` 语义**，也不参与快照哈希——任何新调用方都该用 `/datasets/*`。**这组端点是主任裁决对 K1（2026-11-08 补裁 #11「本仓不补齐 core 的 5 条旧读面」）字面口径的推翻**，追认状态见 `docs/TASKS.md` SVC-DATA-G3 施工记录。**归属裁决（2026-11-12）**：`GET /fundamental/{symbol}` 已删除——`stock_fundamentals` 的 DDL/写者/读者都在 core（`pkg/storage/postgres.go`），本仓不补空表、不冒充读面；基本面读面是 core 的 `GET /api/fundamental/{symbol}`（空态 404 `fundamental_not_found`，缺表由 core `/readyz` 暴露）。

> **`as_of` 与 `adjustment` 为什么必须在参数里**：前者是第二道防前视的输入（aggregator 按 `visible_at <= as_of` 过滤，定义权在本仓，见对表 L2）；后者由**请求方（core）给**、本仓只按参数取数并回算 hash——本仓**不读** `backtest_adjustment_anchors`（owner = core 回测域），否则 hash 口径两处各自算一遍（对表 L3）。

> **`data_version` 稳定性（2026-11-30，DATA-V2-DATA-VERSION-SEMANTICS）**：`metadata.data_version` = 批次坐标 + 内容指纹（`<freq>:<水位>+n=<全表行数>#c=<16hex>`）。同批数据两次 resolve 同值；改一行行情或票池变化 ⇒ 必变；查询时刻 / 日切不进版本。算法唯一实现是 `internal/serving/version.go` 的 `composeDataVersion` / `ParseDataVersion`，语义见 `dataflow.md` §2「数据版本」。core 把它填进 `dataset_snapshot_hash` 后「同 hash ⇒ 同数据版本」才成立；形状不匹配的旧值按「未登记」处理（导出面显式标注，不据此做重放判定）。

> **鉴权策略表（2026-10-25，裁-15 + H4 ②）**：
> - **本仓实际路由**（`servedPolicy`）：`GET /healthz`、`GET /readyz` = Public；`GET /datasets/resolve`、`GET /datasets/{hash}`、`GET /datasets/{hash}/export`、`GET /datasets/{hash}/identity` = `service`（裁-17）+ viewer / trader / admin；**`POST /ingest/points` = 只 `service` + `admin`**。写面不放 `viewer`/`trader`，也不 Public：读档位与写档位混在同一档里，将来给写面收紧就说不清是谁在什么时候为什么放开的。`admin` 之所以必须在：core 的 `pkg/auth` 角色集今天仍是 {viewer, trader, admin}，`service` 要能签发是 QT-71 的活——不开 `admin` 这条腿今天就不可用（代价与订正条件见 ADR-0006「代价」节）。**G3（2026-11-10）**：5 条只读兼容 GET = `service` + viewer / trader / admin；`POST /api/v1/ohlcv/bulk` = any-authenticated（只读 POST，沿用 REV-17 口径，匿名仍拒）。**X1c 作业层（2026-11-10）**：`GET /api/sync/jobs`、`GET /api/sync/jobs/{id}`、`GET /api/sync/schedules` = `service` + viewer / trader / admin；`POST /api/sync/jobs`、`{id}/cancel`、`{id}/retry`、`schedules/{id}/run` = trader | admin；`POST /api/sync/schedules`、`PUT`、`DELETE`、`{id}/toggle` = admin（沿用 REV-17「排程管理 admin、其余变更 trader」的档位，迁移不重拍）。
> - **REV-17 逐条移植**（`legacyREV17`）：旧 `core:cmd/data` 的 28 条策略（排程管理 admin / 其余变更 trader / `POST /screen` 与 `POST /api/v1/ohlcv/bulk` any-authenticated）已逐条搬入本仓；**`POST /api/v1/ohlcv/bulk` 已于 G3（2026-11-10）落地并移入 `servedPolicy`；8 条作业/排程策略已于 X1c（2026-11-10）落地并移入 `servedPolicy`（`{id}` 形状、角色结论不变）；`POST /api/ingest/raw` 已于 2026-11-12 随证据归档面落地并移入 `servedPolicy`（角色仍为 `trader|admin`）；**因子同步/派生 4 条已于 2026-11-12 按归属裁决退役删除**（`POST /sync/factors/:factor_name`、`POST /sync/factors/all`、`POST /api/sync/factor-attribution/:factor_name`、`POST /api/sync/factor-ic/:factor_name`）⇒ `legacyREV17` 余 14 条**。core `cmd/data` 已于 `a96d836`（2026-11-08）删除，这 14 条今天**没有任何进程提供服务**；保留这张表是为了端点迁入时「同一路由、同一角色」不再重新拍板。守卫 `TestLegacyREV17PolicyIsVerbatim` + `TestLegacyREV17DecisionsMatchOldService` 钉住档位与结论，且禁止同一路由同时出现在两张表；`TestFactorSyncPolicyIsRetired` 钉住退役的四条不许回流（策略表无条目 + 实际路由 404）。
> - **factors 同步面已退役（2026-11-12）**：因子定义与因子值归 **core 按需求值**（ADR-037：消费点实时求值，data 只提供原始行情/参考数据），`data-service` **不提供** `/sync/factors*`、`/api/sync/factor-attribution*`、`/api/sync/factor-ic*` 任何写面；这些路径今天打过来是 404。core 侧因子缓存缺数据时应触发 core 自己的求值，而不要再提示调用 data 的 `sync/factors/all`（该路径不存在）。
> - **路由计数口径（2026-12-06，V3.0 M0 `UniverseSpec` 后订正）**：`Server.routes()` 实际注册 **34** 条 = **业务 32 条 + 探针 2 条**（`GET /healthz`、`GET /readyz`），二者是同一张表、同一次注册。文档凡说「路由总数」一律指 34，凡说「业务路由」一律指 32，不再混用。34 的构成：探针 2 + 数据集 `/datasets/resolve` `/datasets/{hash}` `/datasets/{hash}/export` `/datasets/{hash}/identity` 4 + 写面 `POST /ingest/points` 1 + 证据归档面 3 + G3 只读兼容面 7 + 作业层 8 + 排程 6 + V3.0 M0 研究面 3。历史：摘除 `/health` 别名后 29→28（2026-11-12）；`DATA-LISTING-WINDOWS` 落 `GET /api/v1/stocks/listing-windows` 后 28→29（2026-11-13）；v2 只读快照导出落 `GET /datasets/{hash}/export` 后 29→30（2026-11-30）；快照身份面落 `GET /datasets/{hash}/identity` 后 30→31（2026-12-01）；V3.0 M0 `UniverseSpec` 落 3 条内部研究面后 31→34（2026-12-06）。核对方法：直接数 `internal/httpapi/server.go` 的 `routes()` 表项，不引外部计数脚本。
> - 守卫：`TestRouteTableEqualsServedPolicy`（路由表 ≡ 实际策略表，**逐条点名 34 条**）；`TestAllDataRoutesFailClosedWhenDependencyUnavailable`（依赖不可用时 32 条业务路由全 503 `dependency_unavailable`，探针除外）；`TestHealthAliasIsRemoved`（`/health` 必须 404，不得以别名身份回来）；`TestServedPolicyWriteRouteRolesAreNarrow`（写面档位只有 service+admin，不 Public、不 any-authenticated）；`TestServedPolicyLegacyReadRoutes`（G3 五条档位 + bulk 不再属 legacy）；`TestIngestPointsAuthTiers`（service/admin 过闸到业务 503，viewer/trader/未知角色 403，无凭证 401）；`TestAuthWireThreeStates`（health 公开 / 无凭证 401 / viewer 可读 / 闸未装配 503）；`TestServedPolicyServiceRole`（service 过闸到 handler、未列角色仍 403、health 仍 Public）；作业层 HTTP 行为由 `internal/httpapi/sync_test.go` 覆盖（202/400/404/409/500/503、空数组、坏 cron、`run` 立即入队、retry/delete/toggle）；证据归档面由 `internal/httpapi/evidence_test.go` 覆盖（201/400/404/503、脱敏先于哈希、分页上限）；快照导出由 `internal/httpapi/export_test.go` 与 `internal/serving/export_test.go` 覆盖（PIT 未来行 500、幂等逐字节一致、未登记版本标注、7 天清理）；快照身份面由 `internal/httpapi/dataset_identity_test.go` 与 `internal/serving/identity_registry_test.go` 覆盖（200 形状 / 404 稳定码 / 重启后逐字节一致 / 登记冲突零写入）；V3.0 M0 研究面由 `internal/httpapi/research_universe_test.go` 与 `internal/universe/universe_test.go` 覆盖（登记 201/幂等 200 / hash 不符 400 / 未知字段 400 / 读回 / 解析研究口径 / 退市边界 / 缺 listing 不可判 / 未接线 503）。
> - **跨仓前置**：core `proxyRequest` 已转发入站 `Authorization`（2026-10-25）；`POST /api/v1/ohlcv/bulk` 经 core 代理不再 401。**写端点调用方**：2026-11-08 起 core 已无投点作业（`INGEST_WRITE_*` 随之删除）；作业层 worker 在本仓进程内直接走 `assembly.Pipeline` → `store.BulkInsert`，不经 HTTP 投点。

### 1.1 服务探针与请求治理（G1，2026-11-07）—— ✅ 代码已落，真实 PG 腿当晚已跑

| 方法 | 路径 | 用途 | 鉴权 |
|---|---|---|---|
| GET | `/healthz` | 进程存活（**不读库**，库挂了也 200）。唯一的存活探针名（X-PROBE-NAMING，2026-11-12） | 无（公开） |
| GET | `/readyz` | 就绪：PG 池可连 + 本仓 DDL 已执行（`SELECT to_regclass('market.ohlcv_daily_qfq')`） | 无（公开） |

> **`/health` 过渡弃用别名已于 2026-11-12 摘除**（X-PROBE-NAMING 收尾）。前置条件已全部满足：
> ① core 的 `docker-compose.yml` healthcheck 与 `tools/local-stack.sh` 已改打 `/healthz`；
> ② 非 core 全仓 `grep -rn "/health\b"` 零残留；③ 本表删行 + `servedPolicy` 同步删条目。
> 现在 `GET /health` 是 **404**（路由不存在），守卫 `TestHealthAliasIsRemoved` 钉住它不得回流。
> 删除动作是单独 commit；core 侧 e2e 复验（三条 PASS）由 core 会话执行并回传。


`/readyz` 三态（`readyBody = {status, store, error?}`）：

| 情形 | HTTP | `status` | `store` |
|---|---|---|---|
| `DATABASE_URL` 为空 / readiness 未注入 | 503 | `not_ready` | `unwired` |
| PG 不可达或 DDL 未执行 | 503 | `not_ready` | `postgres`（`error` 带原因） |
| 正常 | 200 | `ready` | `postgres` |

> **探针必须公开且豁免限流**：否则「鉴权配置坏了」会被读成「进程死了」，或把探针限流读成未登录
> （core 侧 AUD-57 的同型坑：探针 401 会把整站弹到登录页）。实现上公开路由直接注册，不经过
> `requireAuth`，因此也不经过限流。

**限流**：按调用方身份（`username` → `sub` → `open-access` 共用一桶）的进程内令牌桶，默认 **50 rps / 突发 200**
（`internal/httpapi/limit.go`，不引新依赖）。超限 = `429` + `code:"rate_limited"` + `Retry-After: 1`；
**鉴权先于限流**，因此 `401` / `403` 永远不会被 429 顶替。守卫 `TestRateLimitDistinctFromAuthAndProbesExempt`。

**错误码闭合表**：§2 那张表就是**完整清单**——表里没有的码视为缺陷。代码侧唯一分诊点是
`internal/httpapi/server.go` 的 `sentinelCodes`（读面）与 `internal/assembly.WireError`（写面），
未登记错误一律 500 `internal`。读面 11 个哨兵逐条在表里（含
`ErrExportPITViolation → 500 export_pit_violation`），用例
`TestSnapshotExport_FutureRowRejected` 与 `TestResolveAuth_UnauthenticatedIs401WithStableCode`
钉住码字与状态码，防止有人把冲突类错误顺手改成 500、把鉴权失败改成别的码。

**「没有版本」不是错误码**（2026-11-30，DATA-V2-RESOLVE-AUTH）：`data_version` 参与身份
hash，但**缺版本是可降级的未登记**，不是失败——resolve 回 **200 + `metadata.data_version: ""`**，
由消费方（core）据此降级成 `unregistered` 并保留 run。因此：
- `401` 只表达**凭证问题**（`code:"unauthenticated"`，稳定出口在 `internal/httpapi/auth.go`），
  core 用「401 ⇒ 不可降级」与「200 + 空串 ⇒ 可降级」两种可判别信号分诊；
- 禁止用 `401` / `404` / `409` 表达「没有版本」；哨兵 `ErrEmptyDataVersion` 随本单删除
  （哨兵只增不删的**第二个例外**，理由同 `ErrFactorNotFound`：真相不存在了，留着就是两义）。

**分页（统一策略：整段返回 + 声明上界，本轮不引 cursor）**：本仓集合类读端点只有 `GET /api/evidence`，
它以 `limit` / `offset` 分页：`limit` 缺省 20、上限 100，`offset` 必须 ≥ 0；越界一律 400，不静默截断。
`/datasets/resolve` 与 `/datasets/{hash}` 各自只返回**一个**数据集（`{dataset_hash, metadata, pit_eligible, identity?}` / 一个
`Dataset`），不存在「翻页」。声明上界：`POST /ingest/points` ≤ 10000 点 / ≤ 8 MiB（超限 413）；
`POST /api/ingest/raw` ≤ 8 MiB（超限按解码失败 400 `invalid_parameter`，不写半条）。
将来新增任何列表端点，必须**要么**给 `limit` / `cursor`，**要么**在本文写明整段返回的条数上界与超限行为；
不允许「返回全部且不声明」。（`GET /rules` 式整段返回的判据可参照 `tellurion-risk:docs/api-schema.md` §1。）

**幂等（写面重投）**：`POST /ingest/points` 以行主键 + 全列内容比对判定，**重复投的返回码与首次一致**
（200，`persisted` 计入已就位的点，`skipped` 计入重复/非法点）；`source` 参与比对，换源 = 409
`content_conflict`。详见 §3。

### 1.2 可观测最小面（G4 ③）—— 不接 Prometheus，只有一行访问日志

**显式声明**：本服务是单人自托管、单进程，**不引 APM / OpenTelemetry / Prometheus 客户端，
不暴露 `/metrics`**。引入指标栈的运维成本高于它今天能回答的问题；要回答的只有两件：
**每端点错误率**与**延迟**。

实现是一条固定格式的访问日志（`internal/httpapi/server.go` 的 `withAccessLog`，无新依赖）：

```
httpapi: route="GET /datasets/resolve" status=200 dur_ms=3.412318
```

| 字段 | 含义 | 用途 |
|---|---|---|
| `route` | **注册的模式**（如 `/datasets/{hash}`），不是原始路径 | 避免每个 hash 变成一条独立序列 |
| `status` | 最终状态码（含 401/403/429/503） | 错误率 = `status>=500` / 总数；4xx 单看 |
| `dur_ms` | 处理耗时（毫秒，六位小数；微秒级请求也能看出差别） | 平均 / 最大值 |

- 只有进入路由的请求会打日志；**404 / 405 由 ServeMux 直接返回，不在这行里**——排查「调用方
  打错路径」要看调用方日志，不要在本服务日志里找。
- `dur_ms` 受宿主时钟分辨率限制：本机（Windows）实测最小非零间隔约 0.5ms，所以很快的请求会记成
  `0.000000`（含义是「<0.5ms」，不是「零耗时」）。判断量级用慢请求（`/readyz`）与
  `TestAccessLogDurationMeasuresSlowHandler` 的守卫，不要拿 0 当异常。
- 日志里**不写报文内容、不写 token、不写 DSN**。
- 聚合命令（PowerShell 5）与真实输出见 `docs/runbook.md` §2。
- 故障时先看 `/readyz` 的 `error`，再按 §5 的排查顺序定位；**没有指标面板可看，这是有意的**。

### 1.3 V3.0 M0 研究登记面（`UniverseSpec` owner，2026-12-06）

> 设计真相源：`tellurion-docs:docs/design/v3-0-m0-implementation-design.md`（`f435309`）§2.2 / §3 / §7.2。
> 本仓**只做 data owner 的 UniverseSpec**；`ResearchSpec` / `LabelSpec` / `ResearchProtocol` 分别归
> orchestration / analytics，本仓不复制、不建第二证据账，也不建通用研究平台。

**形状唯一来源是 contracts/research**。`internal/universe` 只做适配：把契约哨兵翻译成本仓分诊哨兵、
把登记行与 canonical 绑定。本仓**不持有** `UniverseSpec` 镜像类型——镜像一旦漂移，hash 会「自洽」但形状已坏。

**canonical 与 hash（设计 §3）**：`content_hash = lower_hex(sha256(domain_tag + "\n" + canonical_bytes))`，
域标签 `tellurion.research.universe_spec/v1`。canonical 是**固定字段序、无空白**的 JSON：
`content_hash` 不在其中（它是 canonical 的派生值，不是被编码的字段）；`symbols` 升序去重、`members` 按
`symbol` 升序；日期只 `YYYY-MM-DD`。读回时本仓把登记 hash 补回 JSON 字段交给契约的唯一 `Parse`，
并要求重算的 canonical 与库内字节**逐字节相等**（编码漂移 ⇒ 500 `universe_integrity`）。

**登记幂等与不可变**（`store.UniverseSpecStore`）：

| 输入 | 结果 |
|---|---|
| 首次登记 | 201 `{..., "created": true}` |
| 同 `(id, version)` 同 `content_hash` 重投 | 200 `{..., "created": false}`，保留首次 `created_at` |
| 同 `(id, version)` 异内容 | 409 `universe_immutable`；旧版本永久可读，不覆盖 |
| 同 `content_hash` 异身份 | 409 `hash_conflict`；同字节不得用两个名字冒充两份票池 |
| `content_hash` 缺失 / 形状不合法 / 与重算值不符 | 400 `hash_mismatch`（服务端**不补**派生值） |
| 未知字段 / 尾部多余内容 | 400 `unknown_field`（点名字段） |
| 枚举不在 M0 冻结词表（`membership_rule` / `pit_assertion` / `registration_mode` / `evidence_eligibility`） | 400 `unknown_enum` |
| `version` 不是 `v1` | 400 `unknown_version` |
| 其余形状不自洽（日期倒序 / members 与 symbols 不是同一集合 / 缺规则文本等） | 400 `invalid_spec` |

**解析（`POST .../resolve`，只读 POST）**：

- 请求体只接受 `{"as_of":"YYYY-MM-DD"}`；零填充日期之外的形状（如 `2025-1-2`）⇒ 400 `invalid_as_of`；
  `as_of` 落在 spec 生效区间外 ⇒ 400 `as_of_out_of_range`（不猜最近版本）。
- 响应**恒带** `registration_mode=retrospective_replay`、`evidence_eligibility=research_only`、
  `pit_assertion=not_asserted`、`pit_eligible=false`。显式 symbols **不得**因此被读成历史 Universe PIT 合格；
  bar 读取仍走 data 的 `ReadBarsAsOf`（ADR-049）。字段本身就是这层声明，而不是旁注。
- 逐票 `status` ∈ `included` / `not_yet_listed` / `delisted` / `unavailable`。**退市边界**是闭区间：
  `as_of = delisted_on` 当天仍算在市，`as_of > delisted_on` 标 `delisted` 并**不入选**（退市后不得伪造成交）。
- **缺 listing 数据不可判**：解析必须逐票对上 `market.stocks` 的 `list_date` / `delist_date`；缺行、上市日
  `NULL`、或与 spec 窗口不一致 ⇒ 该票 `unavailable`、整体 `status=incomplete`。HTTP 仍是 200（明确状态，
  不是请求错误），但 `symbols` 里**不含**该票——绝不放行，也不回「空票池成功」。
- `unavailable` 与 G4 的 `environment_failed` 分属两层：前者是「数据不可判」（本端点 200 + 逐票状态），
  后者是依赖故障的结论口径（本端点遇到 PG 不可达仍是 503 `dependency_unavailable`）。
- 库层 CHECK 把诚实口径钉死：`registration_mode` / `evidence_eligibility` / `pit_assertion` 三列只接受
  M0 的单一取值，绕过 Go 直接 INSERT 也会被 PG 拒（`ck_universe_specs_*`）。

**鉴权**：登记 = `service` + `admin`（与 `POST /ingest/points` 同档的内部写）；读回与 resolve = 数据面读档位
（`service` / `viewer` / `trader` / `admin`）。未接线（无 PG）⇒ 503 `dependency_unavailable`，不返回空登记。

## 2. 错误码与 fail-closed 语义

> **本表是目标契约，不是现状**（2026-10-21 实测订正）。逐个哨兵的**真实定义处、执法函数与 HTTP 映射**在
> `tellurion:docs/design/qt-decoupling/data-service-contract-and-ownership.md` §4.1 E 组——本文件不再重述签名，只留分诊口径。
> 三条纪律：① **执法点必须点名到函数**（只写触发条件，实现就会把门放到错误的层）；② 哨兵**只增不删不改语义**；
> ③ 「缺失 ≠ 一个看起来合理的值」——`ErrVisibleAtMissing` 明写不许用 mtime 兜底，与 §5 的「不返回空集」同源。

| 错误 | 今天是否已存在 | 触发 | 调用方行为 |
|---|---|---|---|
| 无凭证 / token 过期 | ✅ 2026-10-25 | 数据面端点未带 / 带了坏 `Bearer` | 401 `unauthenticated`；不重试，补齐凭证 |
| 角色不足 | ✅ 2026-10-25 | 角色不在策略表（数据面接受 `service` / `viewer` / `trader` / `admin`） | 403 `forbidden`；不重试 |
| 鉴权闸未装配 | ✅ 2026-10-25 | 进程未装 `Authorizer` | 503 `auth_unavailable`；**拒绝而非放行** |
| 无 secret 时的写面 | ✅ 2026-11-12 | 未配 `JWT_SECRET` 且未声明 `AUTH_INSECURE_EXPOSURE=loopback-published`，请求变更方法 | 503 `auth_unavailable`；读面保持公开；**拒绝而非放行** |
| 请求超限 | ✅ 2026-11-07（G1） | 同一身份令牌桶耗尽（默认 50 rps / 突发 200；探针豁免） | 429 `rate_limited` + `Retry-After`；不重试到成功为止，按退避重试 |
| `ErrDeclarationMissing` | ✅（`internal/ingest/declaration.go`） | connector 支持某类型却没声明时间语义 | 注册期拒收（fail-closed，不许猜）。⚠️ **本表旧名 `ErrNoTimeSemantics` 作废**，不留两个名字 |
| `ErrDeclarationInvalid` / `ErrDeclarationMismatch` | ✅（`:67` / `:68`） | 声明非法（枚举 / 缺 `VisibleExpr` / 重复）／声明与数据形态矛盾 | 注册期拒收 |
| `ErrUnsupported` | ✅（`internal/ingest/adapter.go`） | 请求了未登记的数据类型 | 400，不返回空集。**不另造 `ErrUnknownDataType`**（同义哨兵会让 `errors.Is` 分诊两义，见对表 E 组） |
| `ErrVisibleAtMissing` | ✅（`tellurion-data:internal/normalize/pit.go`） | 数据点缺 `visible_at` | 拒收该批次；**不许用 mtime 兜底**。⚠️ 代价：历史行无该列、不可回填 ⇒ 与 X1d 加列同批设计（对表 T5） |
| `ErrSnapshotMismatch` | ✅（`tellurion-data:internal/serving/errors.go`） | hash 与返回内容不一致 | 500 + 告警（数据已被篡改或缓存串了）；与「没这个 hash」（404）**必须是两个码** |
| `serving.ErrExportPITViolation` | ✅ 2026-11-30（DATA-V2-READONLY-SNAPSHOT-EXPORT，ADR-042 D10） | 导出包里出现 `visible_at > as_of` 或缺 `visible_at` 的行（快照被篡改 / 串号） | 500 `export_pit_violation`；**fail-visible**：不许静默丢掉未来行后回一份「看起来合法」的包 |
| `serving.ErrExportConflict` | ✅ 2026-11-30（ADR-042 D6） | 同一 `export_id` 下已有不同字节（导出物被改 / 内容变了却复用坐标） | 500 `export_conflict`；不覆盖旧对象，内容变了必须是新 id |
| `serving.ErrIdentityNotRegistered` | ✅ 2026-12-01（`DATA-V2-DATASET-IDENTITY-READ`，ADR-043 D3/T2） | 按 hash 查身份面，但该快照从未登记（或当时 `data_version` 为空、身份不成立） | 404 `dataset_identity_not_registered`；**不许现算当前库冒充历史**（数据订正后旧 hash 不可复算）。与 `snapshot_not_found`（按 hash 取不到数据）是两个码：一个说「没有这份身份」，一个说「没有这份数据」 |
| `ErrMissingParameter` / `ErrInvalidParameter` / `ErrUniverseAmbiguous` / `ErrEmptyUniverse` / `ErrEmptyCalendar` / `ErrUnexpectedSymbol` / `ErrSnapshotNotFound` | ✅（`tellurion-data:internal/serving/errors.go`） | resolve 参数缺失 / 非法 / 票池二义 / 票池为空 / 日历为空 / 越界 symbol；按 hash 取不到 | 400 / 409 / 404 的分诊口径见该文件头注释；哨兵只增不删（**例外仅有两条**：`ErrFactorNotFound` 随裁-14 撤路由删除；`ErrEmptyDataVersion` 随 2026-11-30 DATA-V2-RESOLVE-AUTH 删除——缺版本改走 200 + 空串，不占错误码） |
| `assembly.ErrInvalidBatch` | ✅ 2026-10-25（H4 ②） | 投点批次不合法：缺 `data_type` / 空批次 / 点上的 `data_type` 与批次不一致 / `source` 空白 | 400 `invalid_batch`；**一条哨兵四种报文**（同属「调用方修请求」），拆四条就是 §2 纪律②禁的同义两义 |
| `assembly.ErrBatchTooLarge` | ✅ 2026-10-25（H4 ②） | 批次数 > `MaxPointsPerRequest`（10000） | 413 `batch_too_large`；**整批拒收**，调用方按上界分片，不截断（dataflow §2 红线） |
| `assembly.ErrMisconfigured` | ✅ 2026-10-25（H4 ②） | 装配漏了 registry 或写面 sink | 装配期返回错误；不是数据拒收，处置是改装配代码 |
| `ingest.ErrDeclarationMissing` | ✅（`internal/ingest/declaration.go`） | 投了一个**没有任何 connector 声明过可见语义**的 data_type | 400 `data_type_undeclared`；写面**先查声明再动数据**，不触达 store |
| `normalize.ErrVisibleAtMissing`（= `ingest.ErrVisibleAtMissing` = `store.ErrVisibleAtMissing`） | ✅ | 任一点缺声明锚点 | 400 `visible_at_missing`，**整批不落**；三条路径同一个哨兵同一个码，不留三个名字 |
| `ingest.ErrAnchorInvalid` | ✅（`internal/ingest/gate.go`） | 锚点列有值但解析不出日期 | 400 `anchor_invalid`；与「缺锚点」必须是两个码（一个修数据、一个修采集） |
| `store.ErrWriteTableNotInASet` / `store.ErrUnmappedDataType` | ✅（`internal/store/write.go`） | 目标表在 B/C 集 / 该 data_type 没有写面映射 | 400 `write_table_not_in_a_set` / `data_type_unmapped`；处置不同（换一个不该投的 vs 补一份 spec），所以两个码 |
| `store.ErrContentConflict` | ✅（`internal/store/write.go`） | 同主键已存在且内容不同（含**换源**） | 409 `content_conflict` + **整批回滚**；不许重试成覆盖，走受控修正流程（ADR-0004/0006） |
| `store.ErrDependencyUnavailable` | ✅ 2026-11-07（G4，`internal/store/availability.go`） | PG 拨号失败 / SQLSTATE `08` 连接异常 / 连接或语句超时 / 查询中途断开 | 503 `dependency_unavailable`；**可退避重试**，恢复后同一进程自愈。只包连接层，坏 SQL 仍是 500 |
| `store.ErrInvalidPoint` | ✅（`internal/store/write.go`） | 载荷字段类型不对（如数值列给了字符串） | 400 `invalid_point`；单行折跳计入 `skipped`，与整批拒收分得开 |
| `serving.ErrEvidenceNotFound` | ✅ 2026-11-12（ADR-0010） | 按 `content_hash` 取证据归档，库里没有这一条 | 404 `evidence_not_found`；「未摄取」是明确状态，UI 据此标注「未摄取，不编造引用」，**不许 500** |
| `universe.ErrUnknownField` / `ErrUnknownEnum` / `ErrInvalidVersion` | ✅ 2026-12-06（V3 M0 `UniverseSpec`，`internal/universe/errors.go`） | 登记请求严格解码命中未登记字段 / 枚举不在 M0 词表 / `version != v1` | 400 `unknown_field` / `unknown_enum` / `unknown_version`；服务端不猜、不补默认值 |
| `universe.ErrHashMismatch` | ✅ 2026-12-06 | `content_hash` 缺失、不是 64 位小写 hex、或与 canonical 重算值不符 | 400 `hash_mismatch`；hash 是派生值不是自报值，**禁止**服务端补一个 |
| `universe.ErrInvalidSpec` | ✅ 2026-12-06 | 形状不自洽（日期倒序 / members 与 symbols 不是同一集合 / 缺规则文本 / 成员窗口退市早于上市） | 400 `invalid_spec`；调用方按契约文本修 spec |
| `universe.ErrInvalidAsOf` / `ErrAsOfOutOfRange` | ✅ 2026-12-06 | resolve 的 `as_of` 不是 `YYYY-MM-DD` / 落在 spec 生效区间外 | 400 `invalid_as_of` / `as_of_out_of_range`；不拿区间外的某天猜最近版本 |
| `universe.ErrNotFound` / `ErrImmutable` / `ErrHashConflict` / `ErrIntegrity` | ✅ 2026-12-06 | `(id, version)` 未登记 / 同身份异内容 / 同 hash 异身份 / 库内 canonical 与列不符 | 404 `universe_not_found` / 409 `universe_immutable` / 409 `hash_conflict` / 500 `universe_integrity`；前三个是调用方/身份问题，最后一个是登记账被改坏 |
| `evidence.ErrHashCollision` | ✅ 2026-11-12（ADR-0010） | 同 `content_hash` 已存在且 payload 不同（哈希实现错误或投毒） | 500 `internal`（未登记哨兵走 500）；不覆盖旧值，不重试成成功 |
| 未登记的失败 | —— | 上面都没命中 | 500 `internal`：**不把未知失败伪装成 4xx**（分诊表在 `assembly.WireError`，新增哨兵必须同批登记，否则红在 `TestWireErrorCoversEveryWriteFailure`） |

### 2.1 失败语义四类（G4 ①）

> 只列**今天真的会发生的四类**。每行回答四个问题：HTTP 码、是否重试、是否落痕、调用方该做什么。
> 「落痕」指本仓**留下的证据**；不在本仓的腿必须写明「不在本仓」，不许写成「有日志」。

| 类别 | 触发与判据 | HTTP 码 | 是否重试 | 是否落痕 | 调用方该做什么 | 真实用例 / 为什么没有 |
|---|---|---|---|---|---|---|
| **PG 不可达** | 拨号失败、SQLSTATE `08`、连接/语句超时、查询中途断开；`internal/store.classifyDependency` 统一折成 `store.ErrDependencyUnavailable` | **503** `dependency_unavailable`（读面与写面同码） | **调用方重试**：指数退避（1s 起，封顶 30s），依赖恢复后同一进程自愈。本仓**不在请求内重试** | 是。访问日志 `status=503`；`/readyz` 的 `error`；降级启动时 `data-service: schema not applied yet ...`，恢复时 `schema applied after retry` | 不要当成 404「没数据」，也不要换源/兜底数据；退避重试，连续失败超过 3 分钟告警。503 **不带** `Retry-After`（恢复时间不可知），与 429 区分 | ✅ 真跑：DSN 指向 `127.0.0.1:5999`（无监听）→ `/datasets/resolve`、`/ingest/points` 均 503 且进程不退出（`docs/runbook.md` §7）；单测 `TestDataEndpointsFailClosedWhileDependencyUnavailableAndHeal`、`TestResolveMapsDependencyUnavailableTo503`、`TestClassifyDependency`、`TestIngestPointsMapsWriteFailuresToCodes/pg_unavailable` |
| **数据源配额耗尽** | `ingest.ErrRateLimited`（`internal/ingest/adapter.go`）；由传输/connector 在源侧配额用尽时返回 | **无 HTTP 码**：本仓 HTTP 面没有取数路由，取数由 `/api/sync/jobs*` 的 worker 触发 | 不在同一源上重试；`Registry.Fetch` **换下一个源一次**（`IsRetryable`）。无备源则原样返回作业层 | **在本仓作业层**：`Registry.Fetch` 由 `internal/sync` 的 worker 调用，落痕为 `ingest.sync_jobs.error_message` 与访问日志 | 作业层决定：等配额窗口重置或换源；**不要高频重打**（配额错误重试不会成功，只会把窗口耗得更久） | ✅ 单测 `TestRegistryFetch_QuotaExhaustedFallsBackToNextSource`、`TestRegistryFetch_QuotaExhaustedWithNoFallbackReturnsRateLimited`。**HTTP 面无用例及原因**：没有 HTTP 端点直接调用 `Registry.Fetch`，造不出这个响应 |
| **connector 超时** | 出站 HTTP 客户端超时 / 上游 5xx ⇒ `ingest.ErrUpstreamUnavailable`（`internal/ingest/adapter.go`） | **无 HTTP 码**，同上：取数不在本仓 HTTP 面 | 不在同一源上重试；`Registry.Fetch` 换源一次；无备源则返回作业层 | **在本仓**：传输与 worker 同进程，落痕为 `ingest.sync_jobs.error_message` | 作业层按自己的超时预算重排任务；区分「源慢」与「本仓慢」——本仓的慢看访问日志 `dur_ms` | ✅ 单测 `TestRegistryFetch_FallsBackOnRetryableError`（同一条可重试分诊路径）。**HTTP 面无用例及原因**：同「配额耗尽」，没有路由触发 connector |
| **内容冲突** | 同主键已存在且全列内容不同（含换源）⇒ `store.ErrContentConflict` | **409** `content_conflict` | **不重试**：同一批重放仍是 409，重试不会消解 | 是。访问日志 `status=409`；错误报文带主键（`600519.SH ohlcv_daily`） | **人工判定**：上游改了历史 vs 口径混了；走受控修正，不许改成自动覆盖（ADR-0004/0006）。修好后重投同一批 | ✅ 单测 `TestIngestPointsMapsWriteFailuresToCodes/content_conflict`；落库层 `TestWriter_DifferentContentFailsLoudAndRollsBack`（整批回滚，不写半批）。真库腿 2026-11-07 晚已跑（见 §1 注） |

**两个跨类的硬规矩**：

1. **503 不重试到成功为止**：本仓不在请求内 sleep/重试；HTTP 层只有一次尝试。重试属于**作业侧**
   的调度语义（有退避、有上限、有告警），塞进请求会把「库挂了」变成「请求排队把连接池拖死」。
2. **409 与 503 永不互换**：409 是「数据真的冲突」，503 是「现在读不到」。把 409 读成 503 会让调用方
   无限重试；把 503 读成 409 会让调用方以为历史被改了。

## 3. 幂等性与重试

- `dataset_hash` 是内容寻址。**唯一定义 = `tellurion-contracts:engine/provenance.go` 的 `DatasetSnapshotInput`（六分量：`universe_hash` / `window` / `frequency` / `data_version` / `calendar_hash` / `adjustment_basis`）**，本文件不重述分量（QT-03 于 2026-10-21 冻结；旧四项写法缺 `calendar_hash` 与 `adjustment_basis`，会导致「供应商补一个节假日 → 同 hash 不同结果」，已订正为引用。core 的 `pkg/backtest/contracts` 已迁入 contracts 仓，旧路径作废）。
- 本仓**不许自行实现 hash**：调 `contracts` 的 `DatasetSnapshotInput{...}.Hash()`。
- 同一 hash 的读请求可任意重试（无副作用）；返回内容重算 hash 不符 ⇒ `ErrSnapshotMismatch`。
- **`as_of` 不是身份**（2026-11-30，`DATA-V2-SNAPSHOT-ASOF-NOT-IDENTITY`）：它只决定 PIT 可见上界，不参与 `dataset_snapshot_hash`，也**不参与**缓存同 hash 的等值比较——同一请求换 `as_of`、内容未变 ⇒ 两次都 200 且 hash 不变（快照 `metadata.as_of` 记录**首次物化**的求值坐标，可追溯）；内容变了 `data_version` 会变、hash 会变，同样不是 500。真正的 500 只剩「同 hash 不同内容 / 不同身份分量」这种缓存串号。
- **`identity` 是统一身份的附加字段**（2026-12-01，`I-V04.P4` + `I-V21.P1`，`serving.DatasetIdentity`）：`/datasets/resolve` 在身份成立时多回一个 `identity`（`dataset_snapshot_hash` + 六分量 + `data_version` + 采样口径），既有键语义不变。**未登记 `data_version` 时缺省**（身份缺失，`ErrIdentityMissing`，禁止据此转正）；其 `lake_content_hash` 只在湖侧（D-01）核对过可比性之后才出现，缺失即「两态不可比」，不是「一致」。详见 §3 上文「两态同 hash」口径与 `reports/v2/E-V04-4/report.md`。
- 写入幂等靠 `sync_jobs` / `sync_schedules` 的任务状态 + 数据点主键（目标迁 `ingest`，见 `db-schema.md` §1.5）。
- **`POST /ingest/points` 是内容比对幂等，不是「请求体 hash 幂等」**（H4 ②）：同批次重放 ⇒ 每行走 `ON CONFLICT DO NOTHING` + 全列内容比对 ⇒ no-op 且计入 `persisted`（`persisted` = 「请求点已就位」，不是新增行数）。因此**不需要** `Idempotency-Key`：判定按行做，不按键做，重放与首次的落库结果逐字节一致。三条推论要如实读：
  1. `ingest_time` **不参与比对**（每次重放都不同，比它必然假冲突）——这是有意的排除，代价是「仅入库时刻变化」不算内容变化；
  2. `source` **参与比对**：同一主键换一个源 = 行内容真的变了 ⇒ 409 `content_conflict` 整批回滚，不静默覆盖；
  3. 409 **不可靠重试消解**（同一批重放还是 409），必须人工判定是「上游改了历史」还是「口径混了」，走一次受控修正（本仓还没有那条流程，见 ADR-0004 代价 ④）。

### 3.1 超时与重试边界（G4 ②）

**超时（全部是硬上限，不是「建议」）**：

| 边界 | 值 | 落点 | 到点后的表现 |
|---|---|---|---|
| HTTP 读请求头 | 5s | `cmd/dataservice` `http.Server.ReadHeaderTimeout` | 连接关闭（不是 5xx） |
| HTTP 读请求体 | 30s | `ReadTimeout` | 连接关闭；8 MiB 上限另由 handler 的 `MaxBytesReader` 拦成 413 |
| HTTP 写响应 | 120s | `WriteTimeout`（**声明值**，未在真实负载下定标） | 连接中断；调用方看到的是网络错误，不是 5xx |
| HTTP 空闲连接 | 120s | `IdleTimeout` | 回收 |
| `/readyz` 探针 | 3s | `internal/httpapi` `readinessTimeout` | 503 `not_ready`，`error` 写原因 |
| 启动/重放 DDL 单次 | 30s | `schemaStartupTimeout` | 记为失败；数据端点保持 503，10s 后重试 |
| PG 拨号 | 5s | `internal/store` `connectTimeout` | 503 `dependency_unavailable`（`*pgconn.ConnectError`） |
| PG 单条语句 | 30s | `internal/store` `statementTimeout`（`statement_timeout=30000`） | SQLSTATE `57014` ⇒ 503 `dependency_unavailable` |
| 出站 connector | 各传输客户端自带预算（`internal/transport/*`） | 传输与 worker 同进程；HTTP 面不触发取数 | 超时由 connector 返回 `ErrUpstreamUnavailable`，作业记失败（`sync_jobs.error_message`） |

**重试（本仓的答案几乎都是「不重试」）**：

| 场景 | 本仓重试次数 | 谁重试 | 理由 |
|---|---|---|---|
| 读端点（resolve / snapshot） | 0 | 调用方可任意重试 | 纯读、无副作用；本仓重试只会放大故障时的连接占用 |
| 写端点（ingest/points） | 0 | **调用方/作业侧** | 写入是内容比对幂等，重放安全；请求内重试会在库挂时把连接池拖死 |
| PG 不可达（503） | 0（请求内） | 调用方，指数退避 | 「库什么时候回来」不应由每个请求各自猜；恢复后同一进程自愈 |
| 启动 DDL | 每 10s 一次，**不设上限**，直到成功或进程退出 | 本仓后台 | 单人自托管只看「最终起来」；10s 间隔不构成对库的压测。真实 PG 恢复腿已于 2026-11-07 晚真跑（200→503→200） |
| connector 配额/超时 | 同一源 0 次，换源 1 次 | 作业侧 | 换源是 ETL 语义，不是 HTTP 语义；同源重打只会更糟 |

> **为什么本仓不重试、由作业侧重试**：重试需要三样本仓没有的东西——**任务状态**（同一作业重跑
> 到哪一步）、**退避与上限**（谁来决定第几次放弃）、**告警归属**（失败该通知谁）。三者都在作业层
> （本仓 `internal/sync` 的 worker）。本仓是**无状态数据面**，只负责一次判定的结果；
> 在请求里重试会把「依赖故障」翻译成「请求堆积」，把 503 的可观测性也一起毁掉。
> 反过来，**启动迁移重试是本仓自己的事**：它没有上游作业可依赖，且必须让进程活到库恢复。

## 4. 版本与兼容

- **版本策略（G1，2026-11-07）**：当前路径即 **v1**（`/datasets/*`、`/ingest/*` 不写 `/v1`）。
  **MINOR**（加可选字段 / 加端点 / 加错误码）= 不改路径、旧客户端不感知；**MAJOR**（删字段、改字段语义、
  改已有错误码含义）= 新路径段 `/v2` + 一个版本周期的双写窗口，**禁止同路径改语义**。
  本仓今天没有 openapi 文件（正式 schema 的真相源在 core，QT-50 ③-③），版本纪律以本节 + §2 表为准。
- 协议类型（`UnifiedDataPoint` 等）住在 contracts，版本随契约走。**包名与迁入时机**见对表 A 组注 ①/②：定名 `contracts/dataprotocol`，那一笔挂在 X1b 第一 commit。判据的**条款号是订正过的**（2026-10-22，QT-40 对表 T2 核对上游时逮到）：不许提前迁的那条是 contracts `docs/adr/0001` **①**「本仓只放被 ≥2 个仓使用的类型」（`tellurion-contracts:AGENTS.md` §3 写作「只有单个仓使用的类型属泄漏」），**不是 ③**——③ 管的是 `Config`/`Options`/`Impl` 命名。⚠️ 同一份 ADR 的「代价」节又接受 S1 整包迁时带进 core-only 类型、事后按清单回收，于是「新建包要不要走同一条容忍」成一个真岔路：**两个选项都自洽，登记在 `tellurion-contracts:docs/API.md` §8 待裁 #4，X1a 前挑定并写回本节**，不要 core / data 两侧各按一条施工。
- 端点只增不删；废弃走 `deprecated` 头 + 一个 MINOR 周期。
- 字段语义变更（尤其 `visible_at`）算 breaking，必须走 ADR。

## 5. 不提供什么（边界）

- **不提供「替调用方取数」的写入口**：`POST /ingest/points` 只收**已归一**的点位。给它一个 `FetchRequest` 让它去上游取数 = 把传输实现搬进本仓（AGENTS.md §3 禁区，传输仍在 core）；给它原始报文 = 把归一化口径做成第二套。
- **不提供无界批量**：单次投点 ≤ 10000 点 / ≤ 8 MiB（§1 三条硬规矩之二）。无界批量属于作业层，不是「一个更大的请求」。
- **不接受投送的 `visible_at` / `ingest_time`**（§1 三条硬规矩之一）：本仓不替调用方判定「什么时候可见」。
- 不提供逐 bar / 逐笔取数接口
- **不把本仓做成「HTTP 包装的通用 DB 网关」**（`tellurion:docs/design/qt-decoupling/repo-inventory.md` §1.2 对 ADR-027 §7 的对账结论）：core `cmd/data` 今天那批 `GET /ohlcv/:symbol`、`GET /fundamental/:symbol` 是**逐 symbol 逐日期的 DB 代理形状**，X1b 的归位是**并入 resolve + dataset**，不是原样搬进本仓——逐个端点的去处见对表 D 组
- 不提供回测结果存储（那是 run）
- 不提供策略 / 因子**计算**，也**不提供因子读面**（裁-14 撤掉 `/factors/{name}@{hash}`）——因子定义与值一律由 core 提供；**因子定义与 SeriesSpec 归 strategy**（ADR-027 §2.6.1 / ADR-028 §6），求值在消费点（§7「不做因子服务」）；三条界线的定案见对表 G 组 L1
- 不提供跨 schema join（宁可多一次调用）
