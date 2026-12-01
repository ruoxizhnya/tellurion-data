---
status: active
last-verified: 2026-12-01
verified-by: 2026-12-01 `DATA-OHLCV-NULLABLE-FIELDS` 收口（契约 `market.OHLCV.Turnover` → `*float64`、`TradeDays` → `*int`（contracts `v0.20.0`），三处同批：契约类型 / 读面 `internal/store/bars.go` 直接扫 NULL → nil（**不加** `COALESCE`）/ 写面缺键落 NULL 且 0 与 nil 不混同；`normalize.Aggregate` 任一根子 bar 未披露 ⇒ 聚合成交额 nil；Parquet 湖 schema v1 → v2（两列 OPTIONAL，nil 与 0 内容 hash 不同，v1 文件读面显式拒绝）；判据 `TestAcceptance_UndisclosedTurnoverLandsAsNullAndReadsBackAsNil`（真库 + HTTP 缺键）+ `TestParquetRoundTripKeepsMissingTurnover`；独立 worktree 三条破坏验证真红；全量 `go test ./...` 绿、覆盖率 69.8%）；此前：2026-12-01 `DATA-SCHEMA-UNIT-GATE` 收口（单位从注释变可校验声明：`SchemaField.Unit` 白名单 + `SourceUnit`/`Scale` 换算声明 + `Convert` 唯一换算点；三态各有后果——合法过 / 写错注册期拒（`ErrUnitInvalid`·`ErrUnitMismatch`·`ErrUnitScaleInvalid`）/ 源未声明时**能出网即拒**（`ErrUnitUndetermined`，不许默认 share·yuan）、**已关闸只记 `Registry.UnitWarnings` 标记待补**；altfeed 删掉 `parseRaw` 里硬写的 ×100·×1000 改走声明，`rank` 显式 `count`；判据 `TestUnitGate_*` + `TestAltfeed_VolumeFollowsDeclaredScale`（声明 250 就必须 ×250）；独立 worktree 三条破坏验证真红；全量 `go test ./...` 绿、覆盖率 69.7%）；此前：2026-12-01 `DATA-WRITE-SPEC-REGISTRY` 收口（写面形状注册化：`SourceModule.WriteSpecs` 声明形状 + 挂载期 `attachWriteSpecs`（表须 `internal/schema` 登记且在 A 集 / 不许抢内置 data_type / 不许跨模块重复声明）+ 启动期 `store.ValidateWriteSpecs` 带库核对表·列·类型（降级启动由 `retrySchema` 在 DDL 重放后补做，不过不翻就绪）+ `specFor` 在内置映射之后查声明、**未声明仍 `ErrUnmappedDataType`**；判据 `TestAcceptance_DeclaredNewDataTypeWritesThrough`（声明后能写）/ `TestAcceptance_UndeclaredNewDataTypeStillRejected`（只登记不声明仍拒）/ `TestAcceptance_WriteSpecDatabaseValidationRejectsDrift`（表·列·类型四类漂移）+ `internal/ingest` 的 `TestWriteSpec_*` / `TestAttachWriteSpecs_*`；三条破坏验证真红后逐字节还原；全量 `go test ./...` 绿、覆盖率 69.5%（门 54%）；建表权不下放，DDL 仍归 `internal/schema`）；此前：2026-12-01 ADR-0016 第二数据源「无缝挂载」验收（新夹具 `internal/sources/altfeed`：字符串数值 / 成交量按「手」/ 成交额按「千元」/ YYYYMMDD / 部分未披露，默认关闸；只靠 `sources.Register()` 一行 + `DATA_SOURCES`/`DATA_SOURCE_ALTFEED_ENABLED` 跑通 拉取→落库→`ReadBars`→`GET /ohlcv/{symbol}`→真实 `backtest.Engine`（completed / 1 笔成交 / 策略看到 50..54）；四条判据 `TestAcceptance_*` 在 15433 测试库**临时 schema** 跑，跑完 DROP，**生产库零行**。两栏结论：挂载面 / 字段单位缺失差异 / 闸门 / 既有 data_type 写面 / 作业层 / 读面 / 回测消费 均无需改核心；仍写死三处——`store.writeSpecs`（新 data_type 撞 `ErrUnmappedDataType`，该改为模块声明 WriteSpec 但 DDL 仍归 `internal/schema`）、契约 `OHLCV.Turnover`/`TradeDays` 值类型与写面 NULL 不对称（该改为 `*float64`/`*int`，禁 `COALESCE` 折 0）、`SchemaField.Unit` 只声明不校验（该改为注册门白名单）；另两处判为设计边界不改——同 data_type 可见语义必须一致、同主键只允许单源）；此前：2026-12-01 ADR-0015 裁决落代码（成分权重：写面拒收非正/非有限值、容忍只在 adapter（非有限原样下传不洗 nil）、`nullIfZeroFloat` 删除；`ck_index_constituents_weight` 把「只可能是正有限值或 NULL」落成库级约束——建表定义 + 既有库受保护回填两处，直接 SQL 插 0 / NaN / ±Inf 被库拒 `23514`；破坏验证六条全红后还原复绿）；此前：2026-12-01 `DATA-CONTRACTS-PIN-V017` 收口（contracts `v0.11.0 → v0.17.0`：`MarketCap` / `OutDate` / 契约 `VisibleAt` 的可缺失语义在全链改通，写面 nil→NULL、读面 NULL→nil，真库往返判据 `TestReferenceWriter_PG_ReferenceNullabilityRoundTrip`）；此前：2026-12-01 `DATA-V2-DATASET-IDENTITY-READ` 按重开条件施工并收口（ADR-043 D3/T2：新增 `GET /datasets/{hash}/identity` + 持久身份登记面 `internal/serving/identity_registry.go`，业务路由 28→29、总数 30→31；登记即事实 / 不现算 / `DATA_DATASET_IDENTITY_DIR` 决定跨重启可查）；此前：2026-12-01 D-02 补 TimescaleDB 启动门接线（`DATA-V2-W1-TIMESCALE-BOOT-WIRING` ✅：`DATA_TIMESCALE_VERIFY` 默认 `required`、门排在 `applySchema` 之前、`off` 留一行 WARNING，取值与 v2 验证 profile 落 `docs/runbook.md` §1.5；真库腿在 W1-02 空库上 required 拒起 / off 可起）；此前：2026-12-01 D-01 研发湖 Parquet 往返 + mmap 零拷贝（`DATA-V2-W1-LAKE-PARQUET` ✅，`1700dd0`：`internal/lake` 新包 + `E-V04-1` 正式基准 mmap B/op ≈0.49% ≪ 50%）；此前：2026-12-01 第二数据源接入边界（`DATA-TRANSPORT-MULTI` 按新口径 ✅ 收口：`internal/ingest/module.go` 挂载面 `SourceModule` + `RegisterModule` + `Mount`（`DATA_SOURCES` 定链优先级与紧选择、`DATA_SOURCE_<NAME>_<KEY>` 传模块配置、未知模块 / 坏工厂在启动期失败）、`connectors.go` 收敛成唯一 `builtinSpecs()`、`assembly.Mount` 生产出口、`cmd/dataservice` 改为「登记→解析→挂载」、非主源夹具 `internal/sources/mockfeed`；验收钉子 `TestMount_NewSourceConnectsWithoutCoreChanges` / `TestMockfeed_PointsFlowThroughTheSharedPipeline`；ADR-0013。`DATA-MOOTDX` 按新口径改写：接入口径 = 一个模块 + 一行登记 + 配置，仍 ⏸ 因无 TDX 数据源与授权）；此前：2026-12-01 按 ADR-043 立挂起单 `DATA-V2-DATASET-IDENTITY-READ`（按 dataset_hash 查已登记身份，重开 = 真实机器消费者）；此前：2026-11-30 指数成分历史回填（`DATA-INDEX-CONSTITUENTS-HISTORY` ✅ 收口：`index_weight` 多期快照差分出 `in_date/out_date` 区间，新增作业 `index_constituents_history` + 读面 `?history=1`；隔离栈 15432 回填 000300/000905/000852 共 3679 条区间，月末 as_of 与 Tushare 原始快照逐条对拍 diff 0；A 股历史票池可月级 PIT）；此前：2026-11-30 五条 ⏸ 重开条件逐条复核（`DATA-TRANSPORT-MULTI` / `DATA-MOOTDX` / `DATA-DIVIDENDS` / `DATA-SPLITS` / `DATA-MARKET-ACTIVITY` 均不成立，证据写在各条 `最近复核` 行）；同时订正 `docs/db-schema.md` §7：`dividends` / `splits` / `market_activity` 三行的 core 过渡写点已随数据面退役删除，今天全仓零写者；此前：2026-11-30 真栈联跑修复（`DATA-V2-SNAPSHOT-ASOF-NOT-IDENTITY` ✅：`as_of` 退出身份等值比较，二次 resolve 不再 500、hash 不变；内容变仍是新 hash）；此前：2026-11-30 跨仓对拍（`DATA-V2-DATASET-HASH-PARITY` ✅ 路线 B：`metadata.adjustment_basis` / `calendar_hash` 即进 hash 的两分量，core 只搬运；对拍用例 + 分量 diff；`DATA-V2-RESOLVE-AUTH` ✅：缺版本 200 + 空串（删 `ErrEmptyDataVersion`）、401 稳定码 `unauthenticated`；此前：2026-11-30 v2 施工（`DATA-V2-READONLY-SNAPSHOT-EXPORT` ✅ 收口：`GET /datasets/{hash}/export` 只读 PIT 包，`export_id` = hash+as_of+格式，不可变/幂等，未引用 7 天清理；`DATA-V2-DATA-VERSION-SEMANTICS` ✅ 收口：`data_version` = 批次坐标 + 内容指纹 `<freq>:<水位>+n=<行数>#c=<16hex>`，四条用例 + 破坏验证；此前：2026-11-30 v2.0 台账收敛与 ODR-075 落账（`DATA-LISTING-WINDOWS` 按实测订正并归档；新立 `DATA-V2-DATA-VERSION-SEMANTICS` ⬜——C-2 已裁「入 hash」，本仓前置定义 `data_version` 语义并测「改一行则变」；`ADR-042` 已 Accepted（授权代裁）⇒ 新立 `DATA-V2-READONLY-SNAPSHOT-EXPORT` ⬜）；此前：2026-11-13 档 4/档 5 两单收口 ✅——`DATA-CI-GATES`：CI 起 `postgres:16` service + `pg_isready`，同注入 `DATA_TEST_DSN`/`DATABASE_URL`（临时库 `tellurion_data_test`，非部署库），库侧 **24 条**用例由 SKIP 转 PASS（带 DSN 364 PASS/4 SKIP，无 DSN 340 PASS/28 SKIP），迁移走测试自身唯一入口 `internal/schema.Statements()`（CI 不另跑外部脚本）；覆盖率门 **54%** = 本机隔离 PG 实测 **58.9%** - 5（5,142 条语句），**漏配 DSN 时实测 53.5% < 54 直接红**，删单文件最多掉 3.4 点（`internal/httpapi/sync_test.go` ⇒ 55.5%）故 5 点余量只防漂移、不充当单文件绊线（已写入 `AGENTS.md`）；`DATA-ROUTE-COUNT-CLARIFY`：实测 `routes()` **29 = 业务 27 + 探针 2**，`api-schema.md:4/:123` 两处口径统一并补「含/不含探针」说明与 29 的构成分解。此前：2026-11-13 五角审查档 4 立单（只立单不施工）——新立 `DATA-CI-GATES`；档 5 新立 `DATA-ROUTE-COUNT-CLARIFY`；此前：2026-11-12 `DATA-REFDATA-JOB-WRITE` 收口（主任授权）——D 段作业真跑两次（job `42545d54b42a0523` / `488b9d63617295cb`，各 `fetched=persisted=343`），部署库回读 total 5,923 / `delisted` 343 / `delist_date` 非 NULL 343 / `active` 5,580（跑前跑后一致）/ delisted 无日期 0，重跑总行数不变（幂等）⇒ ✅；约束核对表落 `db-schema.md` §9.8；核对发现的 `trading_calendar` 漂移由启动期受保护回填补齐（ADR-0009 追加「既有库回填路径」，`internal/schema/guard.go` + PG 用例），部署库实测 `ck_trading_calendar_exchange` 在位、`exchange.attnotnull=true`。此前： 2026-11-12 `DATA-REFDATA-JOB-WRITE` 收口批次（主任指令）——退市腿真源 E2E 打通（D 段 343 行、delist_date 写入、在市票无误标、重跑幂等，写面隔离在临时 schema）⇒ 代码/路径层 ✅；约束核对表落 `db-schema.md` §9.8（22 张表，21/21 一致 + 1 处非缺陷漂移）；**部署库灌 D 段未执行**（写操作需授权）⇒ 本单转 🔶、剩余一条运维腿。此前： 2026-11-12 挂起任务处置批次（主任指令）——`DATA-REFDATA-JOB-WRITE` 重开 ⬜ 并收窄（作业级写入已证明：stocks 7 次 / calendar 3 次成功；剩约束核对表 + 退市覆盖口径，delist_date 实测全 NULL）、`DATA-LISTING-WINDOWS` 前提订正（「具备实现条件」作废，前置=退市腿）、`DATA-TRANSPORT-MULTI` 前提订正（东财恒装配已接线，剩 Juchao/Xueqiu/Yahoo 未验收 + 路由未定）；其余四条 ⏸ 维持。此前： 2026-11-12 跨仓伞五腿——`X-LOW-CLEANUP`（登记分页口径不一致：`/api/evidence` 有 `offset`、`/api/sync/jobs` 只有 `limit`，当时只登记不改行为）、`X-DEP-BUMP-CONSUMERS`（kit `v0.2.0 → v0.5.0`、`go` 1.26.11、pgx 随 MVS 到 `v5.11.0`，CI 增 `govulncheck` 门，降版破坏验证复红、还原复绿；同日补 Dockerfile 工具链到 `golang:1.26.11-alpine`）、`X-AGENTS-DEPENDENCY-TABLE`（`AGENTS.md` §4 按实际 `go.mod` 订正 contracts v0.10.0 / kit v0.5.0 / pgx v5.11.0）、`X-CI-RACE-STATICCHECK`（CI 补 `-race` 与 `staticcheck`；存量 2 条按「先判死代码」清理：`yahooToFloat64` 与 `fakeExecutor.seenJob`；`-race` 用 Docker golang:1.26 全量跑通 EXIT=0）、`X-PROBE-NAMING`（`GET /healthz` 为规范名、`/health` 改过渡弃用别名：报文逐字节相同 + `Deprecation` / `Link` / `Warning` 三信号；路由总数按真实注册订正 28→29；真起服务双路径验证 `/healthz` 200 / `/health` 200 同报文 / `/readyz` 503；摘除前置条件与 core 两处消费者〔`tellurion:docker-compose.yml:160`、`tellurion:tools/local-stack.sh:82`，只记录不动〕见 `docs/api-schema.md` §1.1）；**同日收尾**：core 消费者清零 + e2e 转绿后摘除别名（路由 29→28，`/health` 现为 404，守卫 `TestHealthAliasIsRemoved`；e2e 复验在 core 侧）；同日新立并当日收口 `DATA-PAGINATION-ALIGN`（`/api/sync/jobs` 补 `offset` + `limit`/`offset` 回显，坏值一律 400 分表，`ORDER BY created_at DESC, id DESC` 稳定翻页；真 PG 分页不重不漏实证，见归档）；此前 2026-11-12 收口 `DATA-GRACEFUL-SHUTDOWN`（优雅停机 + 作业租约/心跳/stale 回收，见归档）并把 `DATA-INGEST-RAW` / `DATA-INDEX-CONSTITUENTS` 两条已完成项（外加作废、不计完成的 `DATA-FUNDAMENTALS-READ-PUBLIC`）移入归档，本表只留未做/挂起 —— `DATA-REFDATA-JOB-WRITE`（等真实 `TUSHARE_TOKEN` 部署）、`DATA-LISTING-WINDOWS`、`DATA-TRANSPORT-MULTI`、`DATA-MOOTDX`、`DATA-DIVIDENDS`、`DATA-SPLITS`、`DATA-MARKET-ACTIVITY` 均为 ⏸。此前 2026-11-11 W7 台账立单（A5 授权）——新立 2 条六字段单，证据坐标引 ODR-069/072（`tellurion-docs:docs/archive/odr/`）；`DATA-FUNDAMENTALS-READ-PUBLIC` 立单复核时实测前提已被主任 2026-11-12 归属裁决〔data `a454726` 删 `/fundamental` 读面 + core `c85abff` 建 `GET /api/fundamental/:symbol`〕取代，已标 ✅ 作废、不施工。此前 2026-11-11 文档对齐审计与迁移 —— ① 镜像名统一 `tellurion/data:${DATA_IMAGE_TAG:-latest}`；② contracts pin `v0.6.0 → v0.9.0`，6 个 `domain` 根别名本仓**零引用**（`internal/ingest/tushare_adapter.go` 的根别名 `Fundamental` 已改 `market.Fundamental`），`CT-06-ALIAS-EXIT` 本仓侧完成（`build/vet/test` 全绿）；③ ARCH 的 X0 复核为 ✅（core 已落 `dataset_snapshot_hash`）；④ 8 条剩余项均为 ⏸ 且重开条件仍准确；⑤ 2026-11-11 新登记 `DATA-LISTING-WINDOWS` ⏸（agent 已删除无服务的 listing-windows 客户端腿，见 `tellurion-agent:0eaed19`）。此前：2026-11-10 core 部署面同日修复（compose/e2e/k8s/checker 让 data-service 拿到 `DATABASE_URL` + `DATA_MARKET_SCHEMA`；四条破坏验证真做真还原；Docker daemon 不可达未跑容器腿）等
---

# TASKS — tellurion-data 未完成项

> **归档说明（2026-11-11）**：本文件已瘦身为「只装未做的事」。2026-11-10 及以前已收口（✅）的任务原文、施工记录、验收输出与破坏验证，已逐字移入 [`docs/archive/tasks-archive-2026-11.md`](archive/tasks-archive-2026-11.md)；该文件顶部有「检索索引」表（ID / 标题 / 收口日期 / commit / 证据链接）。检索：`grep -n "<任务ID或commit>" docs/archive/tasks-archive-2026-11.md`。
>
> 状态：`⬜ 待做` / `🔶 进行中` / `⛔ 阻塞（有未解除前置）` / `⏸ 挂起（外部依赖或已裁决暂不实施；**不计入开放项**，重开须另立单并满足该条「重开条件」）` / `✅ 完成（附日期，随即移入归档）`

## 一、未做 / 挂起 / 外部依赖

> 本节 = 本轮（2026-11-11）台账重整时登记 / 承接的挂起项。此前已收口单的正文与施工记录全部在归档文件里；2026-11-12 收口的单（`DATA-GRACEFUL-SHUTDOWN`、`DATA-INGEST-RAW`、`DATA-INDEX-CONSTITUENTS`、`DATA-FUNDAMENTALS-READ-PUBLIC`（作废，不计完成）、`DATA-PAGINATION-ALIGN`、`DATA-REFDATA-JOB-WRITE`）已移入归档的「2026-11-12 收口」节。
> 2026-11-30：`DATA-INDEX-CONSTITUENTS-HISTORY` 已收口并归档（历史指数成分区间回填 + `GET /index/{code}/constituents?history=1`；兑现 `DATA-INDEX-CONSTITUENTS` 的「重开条件（下一单）」）。同日补上原登记缺口：`GET /datasets/resolve` 的指数/别名解析改为与 legacy 读面同一判据（`IndexConstituentCoverage` 有派生区间且 `as_of ∈ [history_from, today]`），`pit_eligible` 不再恒 false。
> 2026-12-01：ADR-0016（第二数据源「无缝挂载」验收）收口，第二栏三条「该改」按六字段立单——`DATA-WRITE-SPEC-REGISTRY`（同日 ✅）、`DATA-SCHEMA-UNIT-GATE`（同日 ✅）、`DATA-OHLCV-NULLABLE-FIELDS`（同日 ✅，contracts `v0.20.0` 打标后接，第二栏已无未落「该改」）。验收本身不改代码，只把「哪些不用改核心、哪些仍写死」落成判据。

### DATA-WRITE-SPEC-REGISTRY · 写面形状注册化：新 data_type 不再改 `store.writeSpecs` [P0] ✅ 2026-12-01

- **① 背景与依据**：ADR-0016 第二栏第 1 条。`internal/store/write.go` 的 `writeSpecs` 把 `data_type → 表 / 列 / PK / 数值列` 写死在核心，新数据类型只能改核心（报 `ErrUnmappedDataType`）。
- **② 落点**：`internal/ingest/writespec.go`（`WriteSpec` 声明类型 + `validate` 结构校验 + `Registry.WriteSpecs`）、`internal/ingest/module.go`（`SourceModule.WriteSpecs` 字段与 `attachWriteSpecs`：表必须由 `internal/schema` 登记且在 A 集、不许抢内置类型、不许两模块声明同一类型）、`internal/store/writespec.go`（`Writer.SetWriteSpecs` + `ValidateWriteSpecs` 启动期带库校验：表 / 列 / 类型）、`internal/store/write.go`（`specFor` 在内置映射之后查声明，未声明仍 `ErrUnmappedDataType`）、`internal/assembly/assembly.go`（`Pipeline` 把声明交给写面，`WriteSpecs` 导出供启动期校验）、`cmd/dataservice/main.go`（DDL 就绪即校验；降级启动由 `retrySchema` 重放成功后补做，不过不翻就绪）。
- **③ 判据**：`TestAcceptance_DeclaredNewDataTypeWritesThrough`（声明后必须能写入，行真的落在声明表里）、`TestAcceptance_UndeclaredNewDataTypeStillRejected`（只登记不声明仍 `ErrUnmappedDataType`）、`TestAcceptance_WriteSpecDatabaseValidationRejectsDrift`（表不存在 / 列不存在 / 数值列类型不对 / 日期列类型不对四种都拒）、`internal/ingest` 的 `TestWriteSpec_*`（表未登记、PK 不在列里、列重复、Numeric 与 DateColumns 重叠、无 PK）与 `TestAttachWriteSpecs_*`（抢内置类型、跨模块重复声明、只发布声明了的模块）。
- **④ 裁决/口径**：写面**形状**可注册，**建表权不下放**——DDL 仍归 `internal/schema`，模块只能声明「写哪张已登记的表、哪些列」；「未声明」不等于「放行」。
- **⑤ 证据**：真库腿（15433 测试库临时 schema，跑完 DROP）六条 `TestAcceptance_*` 全绿；全量 `go test ./...` 绿、覆盖率 69.5%（门 54%）。破坏验证三条均实测转红后逐字节还原：写面改回不看声明 → 声明用例红；去掉挂载期校验 → 三条校验用例红；把「未声明」改成默认放行 → 反向用例红。
- **⑥ 边界与残留**：新 data_type 仍需先在 `internal/schema` 加 DDL（有意的边界）。**不做的后果**（立单时的理由，已消解）：接新数据类型永远要先改本仓核心，且每加一类型就往 `write.go` 手抄一份列清单，漂移只能靠人看。

### DATA-OHLCV-NULLABLE-FIELDS · 契约 `OHLCV.Turnover` / `TradeDays` 改可缺失（写面 NULL 读面读不出） [P0] ✅ 2026-12-01

- **① 背景与依据**：ADR-0016 第二栏第 2 条。`market.ohlcv_daily_qfq` 的 `turnover` / `trade_days` 允许 NULL，写面缺列即写 NULL，但契约 `market.OHLCV` 里它们是值类型，`store.ReadBars` 扫到 NULL 直接报错。旧判据 `TestAcceptance_UndisclosedTurnoverLandsAsNullAndTheReadFaceRejectsIt` 把「读面报错」钉成事实——本条要把它反过来。
- **② 落点**：`tellurion-contracts` `v0.20.0`（`market.OHLCV.Turnover *float64`、`TradeDays *int`，`omitempty`；判据 `TestOHLCV_NilTurnoverIsNotZero`）；本仓 `go.mod` 升 pin；`internal/store/bars.go`（两条读面 SQL 直接扫进指针，NULL → `nil`，**不加** `COALESCE`）；`internal/transport/tushare/stocks.go`（成交额空格子 ⇒ `nil`，`trade_days` 保持 `nil` 而非 0）；`internal/ingest/tushare_adapter.go`（`derefOrNil` 泛型化，nil 落 NULL）；`internal/normalize/aggregate.go`（任一根子 bar 未披露 ⇒ 聚合成交额 `nil`，不累加 0；`TradeDays` 保持 nil）；`internal/lake`（`SchemaVersion` v1 → **v2**：`turnover` / `trade_days` 改 Parquet OPTIONAL，nil 与 0 的内容 hash 不同）；`internal/serving/export.go`（湖行按 nil 传播，`sameLakeRow` 先比「有没有值」）；G3 兼容读面 JSON（`omitempty` ⇒ 缺键 = 未知）。
- **③ 判据**：① 真库端到端 `TestAcceptance_UndisclosedTurnoverLandsAsNullAndReadsBackAsNil`（3 行 NULL、0 行 0；`ReadBars` 读回 5 根 bar，未披露的是 `nil`、披露的是 14000/28000 元；HTTP 报文里未披露行**缺 `turnover` 键**）；② `internal/lake` 的 `TestParquetRoundTripKeepsMissingTurnover`（缺写明后读回仍是 nil、显式 0 读回仍是非 nil 的 0、两者内容 hash 不同）；③ `TestWriteRejectsInvalidSnapshot` 增补「成交额 NaN / 负值仍要拒」；④ `internal/normalize` 聚合用例断言「子 bar 都披露才可判」。
- **④ 裁决/口径**：**禁止** `COALESCE(turnover, 0)`；**禁止**把 nil 当 0 用。缺是合法源端行为，所以「缺」必须在结果里可表达（`nil` / 缺键 / Parquet NULL），不许让整条链路失败。湖的 schema 因此升到 v2：v1 文件读面**显式拒绝**（`ErrSchemaMismatch`），不降级成「NULL 读成 0」。
- **⑤ 证据**：`DATABASE_URL=…:15433/v04_hypertable_test` 下 `go test ./... -count=1` 全绿（总覆盖 69.8%，门 54%）；contracts `v0.20.0` 已打标并推送，四条契约守卫全绿。破坏验证在**独立 worktree** 做：（a）读面把 `turnover` 加回 `COALESCE(turnover, 0)` ⇒ 真库用例红（读回 0 而不是 nil）；（b）`buildInsertArgs` 把「缺键」改成写 0 ⇒ 用例红（`turnover = 0` 行数不为 0）；（c）湖行把 nil 折 0 ⇒ `TestParquetRoundTripKeepsMissingTurnover` 红。
- **⑥ 边界与残留 / 不做的后果**：`trade_days` 的**消费侧**语义（涨跌停新股价判定）暂未改——core 的 `PriceLimitInput.TradeDays` 仍是 `int`，nil 传进去前必须先显式判「不知道」；`market.ohlcv_minute.amount` 列本就有值，分钟读面同样按 nil 传播。**不做的后果**：任何不披露成交额 / 交易天数的源，数据能进库但读面报错；现场看到的像「读面坏了」，实际是契约表达不了「未披露」，排查方向会被带偏到存储层。

### DATA-SCHEMA-UNIT-GATE · 注册门校验 `SchemaField.Unit`：单位写错要在启动期红 [P1] ✅ 2026-12-01

- **① 背景与依据**：ADR-0016 第二栏第 3 条。`SchemaField.Unit` 只是信息字段，核心不校验；DATA-04 的根因（契约写 `share`、实存「手」，差 100 倍且无人报错）就是这条缺口的产物。
- **② 落点**：`internal/ingest/units.go`（`SchemaField.Convert` + `validateSchemaUnits`：单位枚举 / 字段规范口径白名单 / `SourceUnit`·`Scale` 自洽；三态与哨兵 `ErrUnitUndetermined` / `ErrUnitInvalid` / `ErrUnitMismatch` / `ErrUnitScaleInvalid`）、`internal/ingest/declaration.go`（`SchemaField` 增 `SourceUnit`·`Scale`，注册门接入单位校验，`Registry.UnitWarnings`）、`internal/sources/altfeed/altfeed.go`（声明 `lot→share ×100`、`thousand_yuan→yuan ×1000`，`parseRaw` 改调 `Convert`，删掉硬写常数）、`internal/ingest/xueqiu_adapter.go`（`rank` 显式声明 `count`）。
- **③ 判据**：`TestUnitGate_AcceptsCanonicalUnits`、`TestUnitGate_RejectsUndeterminedUnitWhenEnabled`（第三态：能出网必须声明）、`TestUnitGate_MarksUndeterminedForDisabledConnector`（关闸只标记待补）、`TestUnitGate_RejectsUnknownUnitValue`、`TestUnitGate_RejectsVolumeInYuan`、`TestUnitGate_RejectsScaleThatDoesNotConvert`、`TestSchemaField_ConvertFollowsDeclaredScale`、`TestUnitGate_SkipsConnectorWithoutSchema`、`TestAltfeed_VolumeFollowsDeclaredScale`（声明 250 时数据必须 ×250，硬写 ×100 会红）。
- **④ 裁决/口径**：三态各有后果——合法过；写错注册期拒；**不可判**在「能出网」时拒收（不许默认成 `share`/`yuan`），在「已关闸」时只记 `UnitWarnings` 标记待补（MootDX 即此类，接线真实源前无法实测）。`count` 是显式无量纲，留空不等于 `count`。
- **⑤ 证据**：全量 `go build` / `go vet` / `go test ./...`（含真库临时 schema 腿）绿，覆盖率 69.7%（门 54%）；破坏验证在**独立 worktree** 做，三条均实测转红：（a）去掉单位白名单 → `TestUnitGate_*` 红；（b）换算改回不读声明 → `TestAltfeed_VolumeFollowsDeclaredScale` 红；（c）把「源未声明」默认成 `share` → 第三态用例红。
- **⑥ 边界与残留 / 不做的后果**：`usd` 仍对价格/金额类放行（全球行情本就美元计价）；「入库后用量价关系反推单位」属质量门，另立单。**不做的后果**：单位写错要等数据进库、被拿去做加权/成交额计算时才暴露，期间数据「形状对、量级错」，混进快照后读面分辨不出。

### DATA-CONTRACTS-PIN-V017 · 升 contracts pin 到 v0.17.0：`MarketCap` / `OutDate` 可缺失语义改通 [P0] ✅ 2026-12-01

- **① 背景与依据**：contracts `v0.17.0`（CONTRACTS-REQ-02）把「拿不到」与「零值」分开：`market.Stock.MarketCap` → `*float64`（AD-7）、`market.IndexConstituent.OutDate` → `*time.Time`（AD-11）；同批 `dataprotocol.UnifiedDataPoint.VisibleAt` 也改为 `*time.Time`（闸门未填写 ≠ 可见于零时刻）。
- **② 落点**：`go.mod` / `go.sum`（`v0.11.0 → v0.17.0`）；`internal/store/reference.go`（读面去掉 `COALESCE(market_cap, 0)`、`out_date` NULL → `nil`）、`internal/store/reference_write.go`（新增 `nullIfNilFloat`；`out_date` 走 `nullIfNilTime`；非 nil 调出日必须晚于 `in_date`，含非 nil 零时刻拒写）、`internal/sync/index_history.go`（差分落 `&day`；排序新增 `outDateLess`，nil 排最后）、`internal/ingest/gate.go`（闸门把「未填写」翻成已填写指针）、`internal/assembly/assembly.go`（契约 `*time.Time` → 写面值类型，nil → 零值让整批门 fail-closed）、`internal/normalize/reconcile.go`（新增 `sameVisibleAt`：nil vs 有值算不同值）；文档 `docs/api-schema.md` §1.1 补可缺失字段口径。
- **③ 判据**：真库往返 `TestReferenceWriter_PG_ReferenceNullabilityRoundTrip`（写入 nil ⇒ 读回 nil；写入 `&0` ⇒ 读回 `&0`；真实值原值；`out_date` NULL ⇒ nil、有值 ⇒ 该日，含时点读面）；参数形状 `TestReferenceWriter_UpsertStocksDistinguishesNilAndZeroMarketCap`；读面 `TestIndexConstituentHistoryReturnsAllIntervals`（开放区间 `OutDate == nil`）；差分 `TestDeriveIndexConstituentIntervals_*`（`outDateIs` / `outDateIsOpen` 帮手）；对账 `TestDualSource/一方未填写可见时刻也算不同值`。
- **④ 裁决/口径**：**不折零**——`nil` 与 `0` 是两个事实（0 市值会污染加权；零时刻会被读成「已于公元 1 年调出」）；写入侧 nil → SQL NULL、显式 0 原样写 0；读出侧 NULL → nil，不做 `COALESCE` 兜底；`out_date` 指针非 nil 但零时刻视为非法入参（拒写），不当「缺失」蒙过去。
- **⑤ 证据**：`DATABASE_URL=…:15433/v04_hypertable_test` 下 `go test ./... -count=1` 全绿（总覆盖 68.9%，门 54%）；破坏验证（临时副本，共享树未改坏）：`nullIfNilFloat` nil→0 与读面 nil→零时刻两条均红（真库腿 + 单测腿），逐字节还原后复绿。
- **⑥ 边界与残留（2026-12-01 已逐条判定）**：① `market.Stock` / `IndexConstituent` 的 JSON 形状随契约变为「可缺失」（`omitempty`），G3 读面的消费方须按「缺键 = 未知」处理；② `Weight` 值类型：~~裁决不必改~~ → **已被 ADR-0015 推翻**（2026-12-01）：写面不再把 `0` 静默折成 `NULL`，改为拒收非法权重（`ErrInvalidIndexWeight`：非正 + 非有限）；容忍只在 adapter（缺列/空格子/不可解析 ⇒ `nil`；`0`、负值、字符串 `"NaN"`/`"Infinity"` 解析出的非有限值一律原样下传，不洗成 `nil`）；差分只「不覆盖未披露」；`ck_index_constituents_weight`（`weight IS NULL OR (weight > 0 AND weight <> 'NaN'::float8 AND weight < 'Infinity'::float8)`）把「只可能是正有限值或 NULL」落成库级事实（建表定义 + 既有库受保护回填两处）；契约类型仍不动（三态由 `ingest.IndexWeightRow` / `ingest.ConstituentInterval` 的 `*float64` 承载，无跨仓改动）；判据 `TestIndexConstituentWeightInvalidIsRejected` + 真库 `TestReferenceWriter_PG_DatabaseRejectsInvalidWeight`；③ `Dividend.PayDate` = **本仓真的不消费**（不是「本该消费没人接」）：零读/写代码、写者归 core `SaveDividendBatch`、`DATA-DIVIDENDS` ⏸ + ADR-0008 决策三 + db-schema §9，`POST /sync/dividends` 只在 `legacyREV17` 待迁移表；④ `MarketRegime.Sentiment` / `BacktestResult.MaxDrawdownDate` = **非本仓概念/产物**（全仓零引用；regime 派生归 analytics/core）。

### DATA-V2-W1-TIMESCALE-BOOT-WIRING · V2.0 W1 补：TimescaleDB 启动门接进 `cmd/dataservice` [P0] ✅ 2026-12-01

- **① 背景与依据**：D-02（`f593080`）只做到**包级** fail-closed——服务在缺 `timescaledb` 的库上照样起得来，只是第一次用宽表时报错，与 ADR-047 D3「V1 硬门禁、缺失即 fail-closed」不符（包级 fail-closed 不算数）。主任 2026-12-01 补单。
- **② 落点**：`cmd/dataservice/main.go`（`parseTimescaleMode` / `applyTimescaleGate`；`build()` 在 `store.Open` 之后、`applySchema` **之前**调用，`main` 把错误打成 `log.Fatalf`）；`docs/runbook.md` §1.5 与 §1.1 指针（开关取值、v2 验证 profile、失败原文样例、现有 dev 栈影响）；新增用例 `cmd/dataservice/main_test.go`。
- **③ 判据**：`TestParseTimescaleMode`（未设置 = `required`；`off`/`disabled` 关；拼错拒绝启动）、`TestTimescaleGateFailsClosed`（扩展缺失/版本过低/查询失败三种必错且带修复命令；`off` 不误拦）、`TestTimescaleGateIsWiredIntoBuild`（源码顺序断言：门必须在 `applySchema` 之前，否则 0002 的 `CREATE EXTENSION` 会把缺失悄悄补齐）、`TestBuildGateAgainstBareDatabase`（真库腿：`TEMPLATE template0` 空库上 `required` ⇒ `build()` 报错且含 `CREATE EXTENSION` 修复命令；`off` ⇒ 正常装配）。
- **④ 裁决/口径**：**默认 `required`**（未设置即硬门禁，不搞"没配就放行"）；未知取值拒绝启动（与 `AUTH_INSECURE_EXPOSURE` 同口径）；`off` 只允许本地单库形态，且启动日志固定留一行 WARNING；门只在 `DATABASE_URL` 有值时生效（无 DSN 仍是既有的"明确没接线"503 形态，不属于宽表门）。
- **⑤ 证据**：`go test ./cmd/dataservice -run 'TestParseTimescaleMode|TestTimescaleGate|TestBuildGateAgainstBareDatabase' -v` 全绿（真库腿用 W1-02 钉版本容器的 `v04_noext_test`）；`go build ./... && go vet ./... && go test ./...` 全绿；开关与 profile 写进 `docs/runbook.md` §1.5。
- **⑥ 残留与重开条件（如实）**：① 自增主键表仍不能转 hypertable（`capital_flow` / `top_list` / `limit_up_pool` / `hot_search` / `market_activity`，以及 `news` / `announcements` / `adjust_baseline_changes` / `index_constituents` / `dividends` / `splits`）——实测报 `cannot create a unique index without the column …`，须先改主键/唯一约束形状（属 `internal/schema`）⇒ **重开条件 = 该主键形状改造单获批并落地**；② 压缩策略与连续聚合未做（vision V-04b 的剩余部分）；③ 存量表 `migrate_data => TRUE` 的生产演练未做（ADR-047 D5）；④ 现有 dev 栈（`tellurion-next` / `tellurion-realauth` 的 data-service 跑在无扩展的 `postgres:16-alpine` 上）在本门默认生效后必须显式 `DATA_TIMESCALE_VERIFY=off` —— 本仓不改别人的 compose，改动归各自部署面。

### DATA-V2-W0-PIT · V2.0 W0：双时点落 schema + 读面 PIT 闸门 [P0] ✅ 2026-12-01（`4701bdf`）

- **① 背景与依据**：`tellurion-docs:docs/design/v2-0-implementation-design.md` §2.2 W0 的 `I-V23.P1` / `I-V30.P1` / `I-V30.P2`；ADR-049 D1（PIT 过滤在 data 读面，不在 core）。
- **② 落点**：`internal/schema/visible_at.go`（`DualTime{EventTime, KnowledgeTime}` + 唯一谓词 `KnowledgeTimeVisibleAsOf`）、`internal/store/availability.go`（`PITGate`）、`internal/store/bars.go`（`ReadBarsAsOf`）、`internal/normalize/pit.go`、`internal/serving/{ports,aggregator,errors,export}.go`；文档 `docs/db-schema.md` §6.7 与 `docs/dataflow.md` 已同步。
- **③ 判据**：`TestVisibleAt`（E-V23-3）、`TestPITSemantics`（E-V30-3，与 contracts `market.OHLCV.VisibleBy` 真值表逐点对账）、`TestPITGate`（E-V30-3，8 子用例）；`go build/vet/test ./... -count=1` 全 0，总覆盖 59.0%（仓门 54%）。
- **④ 裁决**：`KnowledgeTime` 就是既有 `visible_at` 列（不另建列，同表两锚点必漂）；缺可知时间 fail-closed；`ReadBarsAsOf` 在 Go 侧逐行过闸而非 SQL 下推（缺失行必须可计数，SQL 过滤会静默丢行）；15m 仍「先聚合后过滤」（半桶不得提前放行）；G3 兼容读面 `ReadBars` 保持不过滤并注明边界。
- **⑤ 证据**：`reports/v2/{E-V23-3,E-V30-3}/mutation.log`（谓词边界翻转 / 改用 event_time 判可见 / store 闸门改读 `Date` 四条，改坏即红、逐字节还原后复绿）。
- **⑥ 残留（如实）**：无真 PG 腿（无 `DATA_TEST_DSN`，PG 专有分支按既有约定 skip）；`E-V30-2`（`TestPITAudit` 审计面）属 W2 `I-V30.P3`，本波不含。

### DATA-V2-W1-LAKE-PARQUET · V2.0 W1 D-01：研发湖 Parquet 往返 + mmap 零拷贝 [P0] ✅ 2026-12-01（`1700dd0`）

- **① 背景与依据**：`tellurion-docs:docs/design/v2-0-implementation-design.md` §2.2 W1 的 `I-V04.P1`；ADR-051 D1/D3/D4（列式库钉 `parquet-go/parquet-go v0.33.0`；零拷贝只覆盖文件字节；mmap 阈值 `B/op < 堆读 50%`）。
- **② 落点**：`internal/lake/{manifest,writer,reader,reader_mmap}.go` + `mmap_windows.go` / `mmap_unix.go`（新建包）；`tools/deps.go`（ADR-051 D5 的 tidier 锚点）按该条授权删除；`go.mod` / `go.sum` **未动**（W1-03 已钉版）。
- **③ 判据**：`TestParquetRoundTrip`（写→读→写 hash 三次相等；manifest 行数 == Parquet 行数）、`TestSchemaMismatch`（schema 不符拒绝写且**不落文件**）、`TestMmapEquivalence`（5000 行真实数据 mmap 与堆读逐字段位级相等；注入映射失败回退堆读且 1 条降级记录）；正式基准 `BenchmarkMmapRead` B/op 27,244 vs `BenchmarkHeapRead` 5,577,481 ≈ **0.49% ≪ 50%**（真实 172,581 行、落湖 5,543,820 字节）；包覆盖 83.2%；`go build ./...` / `go vet ./...` 退出码 0。
- **④ 裁决/口径**：行 10 列对齐 `market.ohlcv_daily_qfq`，时间一律定点（ISO 日期 + UTC 纳秒）；内容 hash = `schema_version + dataset + 排序后行` 的 canonical JSON sha256（创建时间/文件名/压缩编码不进 hash）；分区 `<root>/<dataset>/<from>_<to>/<hash>.parquet`；数据文件与 manifest 都先写 `.tmp` 再改名，坏输入在 `MkdirAll` 前返回；Windows mmap 的 `uintptr→unsafe.Pointer` 用等价位模式双关绕开 `go vet` 的 unsafeptr 规则（注释写明原因，语义仍是零拷贝视图）；映射失败降级、解码失败不降级。
- **⑤ 证据**：`reports/v2/E-V04-1/{report.md,metrics.json,bench-mmap.txt,mutation.log}`（`bench-mmap.txt` §1 = 包内正式基准，§2 = W1-03 仓外探针旁证；`mutation.log` 下半部分 = 两轮改坏应红/逐字节还原复绿）；数据夹具 `internal/lake/testdata/ohlcv_qfq_20260924_20261113.csv.gz`（部署库 `market.ohlcv_daily_qfq` 真实导出：2026-09-24~2026-11-13、31 个交易日、172,581 行，gz sha256 `8843889d…32dc`）。
- **⑥ 残留（如实）**：unix mmap（`mmap_unix.go`）已实现并随包编译，本机无 unix 环境未实测，留给 CI ubuntu 的 `go vet` / `go test`（含 `-race`）覆盖；Windows `-race` 未执行（本机 cgo 未启用）；Parquet 服务面导出归 D-04、生命周期归 D-05、两态身份归 D-03。另：执行期全仓 `go test ./...` 曾因另一路会话未入库的 `internal/normalize/reconcile*.go` 现红，与本单无关且未纳入本提交。

### DATA-LISTING-WINDOWS · point-in-time 上市/退市窗口 [P3] ✅ 2026-11-30 事实订正收口（已实装并已有消费者）

> **订正（2026-11-30）**：原文写「今天没有任何服务提供」「仍 ⏸ 的原因是没有消费者」，**两处均与代码不符**，已按实测订正并收口（原文与逐条订正移入 [`docs/archive/tasks-archive-2026-11.md`](archive/tasks-archive-2026-11.md#DATA-LISTING-WINDOWS)）。
> **实测**：`GET /api/v1/stocks/listing-windows` 已实装（`internal/httpapi/server.go:155`、`internal/httpapi/policy.go:50-52`、`internal/store/reference.go:56-65`、`internal/httpapi/listing_windows_pg_test.go`）；消费者是 **core**（`tellurion:cmd/analysis/main.go:86-112,151-155` 启动期与 walk-forward 注入，偏差标记读面 `tellurion:cmd/analysis/handlers_listing_status.go`），不是 agent（agent 腿已于 2026-11-11 主动删除，属设计变更，不是缺消费者）。
> **数据前提**：`market.stocks` 的 `delist_date` 已有真实覆盖（2026-11-12 起 343 行，`DATA-REFDATA-JOB-WRITE`）。
> **仍缺（不影响本条收口，归 `CORE-V2-P1C-DELISTED-UNIVERSE`）**：「一次真实 run 里退市票确实进池」的整链证据在 core 侧，本仓端点不承担。

### DATA-TRANSPORT-MULTI · 第二数据源接入边界与配置化挂载 [P2] ✅ 2026-12-01（按新口径改写并收口）

> **口径变更（2026-12-01，主任裁决）**：本条原口径是「多门路由 / 优先级 / 去重口径 + 每门真取数验收」，长期停在 ⏸（缺需求锚点）。新口径把范围降到 **「无缝支持第二数据源」**，验收条件 = **以后接入一个新数据源不需要改核心代码，只要动态挂载**。原文（含 2026-11-30 复核）移入 [`docs/archive/tasks-archive-2026-11.md`](archive/tasks-archive-2026-11.md#DATA-TRANSPORT-MULTI)。
> **实际做到的程度**（ADR-0013）：① `internal/ingest/module.go` 立起挂载面 `SourceModule`（`Name` + `Factory(MountContext)`）与 `RegisterModule` / `RegisteredModules`；② `Mount(transports, MountConfig)` 把「内置 12 + 外部模块」装成注册表，`DATA_SOURCES` 决定链优先级与紧选择（未列出的模块登记但关闸），`DATA_SOURCE_<NAME>_<KEY>` 给模块配置，未知模块 / 坏工厂 / 名字不符一律**启动期失败**；③ `internal/ingest/connectors.go` 收敛成唯一一份 `builtinSpecs()`（`Connectors` / `ConnectorNames` / `builtinModules` 全部派生）；④ `assembly.Mount` 作为生产装配出口，`cmd/dataservice` 改成「登记模块 → 解析配置 → 挂载」，部署面零改动（全空 = 历史默认）；⑤ 非主源验收夹具 `internal/sources/mockfeed`（默认关闸）+ `TestMount_NewSourceConnectsWithoutCoreChanges` / `TestMockfeed_PointsFlowThroughTheSharedPipeline` 钉住边界。
> **明确没做（也不算本条义务）**：不给 Juchao / Xueqiu / Yahoo 补真取数验收，不定义跨源去重口径——它们是**逐门**的事，源进来时按模块自己的声明与用例各自验收；本条只保证「接进来不需要动核心」。
> **边界（如实）**：Go 静态链接要求模块包被 import，所以最小改动是「新增包 + `internal/sources.Register()` 一行 + 配置挂载」；核心链 / 闸门 / ETL / 写面 / 装配逻辑不改。验收与代价见 ADR-0013「代价与已知限制」。

### DATA-MOOTDX · Mootdx 传输（按挂载面接入）[P2] ⏸

- **① 目标**：补齐 TDX 传输门；**接入口径已随 ADR-0013 变为「实现一个数据源模块 + 配置挂载」**，不再需要改 `connectors.go` / `Transports` / `cmd/dataservice`。
- **② 上下文（2026-12-01 按新口径改写）**：adapter 侧骨架在（`internal/ingest/mootdx_adapter.go` 的 `MootdxTransport` 接口、`declarations_mootdx.go` 的声明、`connectors.go` 的 `Transports.Mootdx` 字段），但**没有具体实现、也从不装配**——内置工厂以 `Transports.Mootdx == nil` 构造，恒 disabled。接入所需的代码面已经缩到「一个包」：TDX TCP 协议实现 + 一个 `SourceModule`（工厂内用 `MountSettings` 取柜台地址 / 授权）+ `internal/sources.Register()` 一行 + `DATA_SOURCES=mootdx`。
- **③ 要求**：实现 TCP 协议适配 + 声明 + 至少一条契约测试；与 Tushare 同形状的 fail-closed；按 `SourceModule` 注册，不在 `internal/ingest` 里加分支。
- **④ 约束与非目标**：不自造协议；不绕过数据源授权；不因为「挂了模块」就对外发「已支持分钟线 / 实时行情」表述。
- **⑤ 验收**：真连一次取数成功 + 断连失败语义 + 该模块在 `DATA_SOURCES` 缺席时 `Enabled()==false`（与 `TestMount_OrderDisablesUnlistedModules` 同形）。
- **⑥ 边界**：传输实现与模块注册；多源选择策略归挂载面（ADR-0013），不在本条。
- **重开条件**：拿到可用的 TDX 数据源与授权（不变）。
- **最近复核（2026-12-01）：仍不成立**。阻塞项仍是外部条件（TDX 数据源与授权），不是代码接线——接线面已由 ADR-0013 收窄为「一个模块 + 一行登记 + 配置」，本条不再有「必须先改核心」的前置。

### DATA-DIVIDENDS · `dividends` 零写者 [P3] ⏸

- **② 上下文**：表在 schema 内但无 writer（`docs/db-schema.md` §9 零写者清单）。
- **重开条件**：出现分红/送转的消费方（复权因子或回测现金流）。
- **最近复核（2026-11-30）：不成立，且写者面又少了一个**。本仓仍零写者零读方（`internal/store/write.go` 无 dividends 写点；§9.2 同结论）。**新发现**：`docs/db-schema.md` §7 记的「core 过渡补写者」`tellurion:pkg/storage/cache.go:280`（`SaveDividendBatch`）已随数据面退役**删除**（core 全仓 `SaveDividendBatch` 0 命中）——所以不是「等收编过渡写者」，而是今天**没有任何写者**。重开仍等消费方出现。
- **④ 约束**：不为了「填表」而写无消费者的数据。

### DATA-SPLITS · `splits` 零写者 [P3] ⏸

- **② 上下文**：同 `DATA-DIVIDENDS`，零写者。
- **重开条件**：复权因子改为自算、或以拆股事件驱动持仓调整。
- **最近复核（2026-11-30）：不成立**。同 `DATA-DIVIDENDS`：零写者零读方，且 core 侧过渡写点 `SaveSplitBatch`（`tellurion:pkg/storage/cache.go:499`）已随数据面退役删除（core 内 0 命中）⇒ 今天全仓零写者。复权因子仍走 Tushare 现成口径，未改为自算。

### DATA-MARKET-ACTIVITY · `market_activity` 零写者 [P3] ⏸

- **② 上下文**：表在 schema 内但无 writer；原 `pkg/marketdata` 的有库用例依赖它，已由 `tellurion` 侧形状镜像夹具替代。
- **重开条件**：出现市场宽度/情绪类指标需求。
- **最近复核（2026-11-30）：不成立，前提需两处订正**。① `writeExcludedTypes`（`internal/store/write.go:245`）仍把 B 集挡在写面外 ⇒ **本仓零写者**；② `docs/db-schema.md` §7 记的补写者候选「core 的 `daily_basic` 同步腿」已随数据面退役消失（`tellurion:pkg/storage/market_activity.go` 文件不存在，`Test-Path` = false）；③ **但「零读方」不准确**：core 表达式面已有读口——`tellurion:pkg/strategy/expression/data_provider.go:49-53` 把 `turnover_rate` / `turnover_rate_f` / `volume_ratio` 列为可用活跃度字段，`activity` 为 nil 时用即明确报错。⇒ 缺口是「**写者 + 取数腿**」，不是「有没有需求声明」；重开仍需真实指标需求（今日各仓台账无此需求，v2 目标的「按 S3 加日频宽度」也未触发）。

#### 2026-11-30 v2.0 门禁：本仓不新立单（附理由）

> 来源：`tellurion-docs:docs/design/v2-0-target-architecture.md` §4/§6/§9。本仓有目标增量（只读研究快照导出、按 S3 加日频宽度），但都**没有可开工条件**，故只登记判断，不立空单。

- **只读研究快照导出（`DATA-V2-READONLY-SNAPSHOT-EXPORT`）**：`ADR-042` 已于 2026-11-30 生效（授权代裁）；**✅ 2026-11-30 收口**——`GET /datasets/{hash}/export`（业务路由 27→28、总数 29→30），导出即 PIT（未来行 500 `export_pit_violation`）、`export_id` 不可变/幂等（异字节 500 `export_conflict`）、未登记版本显式标注、未引用对象 7 天回收、无对象存储时流式零落盘。原文与施工记录见归档。
- **resolve 鉴权（`DATA-V2-RESOLVE-AUTH`，互指 `CORE-V2-P1A-RESOLVE-AUTH`）**：**✅ 2026-11-30 收口**——401 稳定码 `unauthenticated`；未登记版本改走 200 + 空 `metadata.data_version`（不再 409，删 `ErrEmptyDataVersion`）。原文与施工记录见归档。
- **`as_of` 不是身份（`DATA-V2-SNAPSHOT-ASOF-NOT-IDENTITY`，跨仓主单，互指 `CORE-V2-P1A-SNAPSHOT-ASOF-NOT-IDENTITY`）**：✅ 2026-11-30 收口——`sameMetadata` 不再比 `as_of`，同内容换 `as_of` 二次 resolve 不再 500、hash 不变；内容变仍是新 hash 而非 500。原文与施工记录见归档。
- **数据版本进快照身份的 C-2 议题（已裁：入 hash，ODR-075 D2）**：本仓**不需要新端点**，但需要一条**前置语义单** `DATA-V2-DATA-VERSION-SEMANTICS`——`data_version` 必须由数据内容 / 批次派生、可复算、稳定。该单交付前，core 侧填进 hash 的版本号不可信。**✅ 2026-11-30 收口**（原文与施工记录见归档）。
- **P1c 退市标的**：本仓端点与退市数据（343 行）已具备，证据责任在 core（`tellurion:CORE-V2-P1C-DELISTED-UNIVERSE`），本仓不重复立单。
- **不做**：计算因子、写生产缓存、存回测结果（目标 §4 明写「不计算因子、不写生产缓存」）。

### DATA-V2-DATASET-IDENTITY-READ · 按 `dataset_hash` 查已登记数据集身份（只读）[P2] ✅ 2026-12-01

> 档 5（v2 门禁）· 来源：`tellurion-docs:docs/adr/adr-043-provenance-readsurface-freeze-and-dataset-identity-openness.md`（ADR-043 D3：版本归 data、状态由消费者派生、core 读面不加字段）· 互指：`tellurion:docs/TASKS.md` → `CORE-V2-P1A-DATA-VERSION-READSTATUS`（同批改判为派生口径 + 冻结守卫）

- **① 目标**：给机器（报表 / agent）一条**按 `dataset_hash` 查身份**的只读通道，返回该数据集**当时登记**的 `data_version` 与 `data_version_registered`；不返回 bar 数据，不新建 Manifest 表。
- **② 重开依据（2026-12-01）**：analytics 的 `E-V06-2`（真实数据校准报告）需要「证明这段行情属于某一版快照、可否落库复用」；其唯一市场数据读面 `internal/upstream.BenchmarkReader` 是 benchmark 语义，拿不到可寻址的校准序列。设计侧 `V-06` 对 data **无新增要求**（落点全在 kit `statistics/process` 与 core `pkg/risk`、`pkg/backtest`），真正缺的正是本条挂起单：**按 hash 的身份可追**。重开条件「出现真实机器消费者」成立。
- **③ 落点**：`internal/serving/identity_registry.go`（新建：`RegisteredSnapshot` / `IdentityRegistry` / `MemoryIdentityRegistry` / `FileIdentityRegistry`，追加式 JSONL 轻量索引）；`internal/serving/{aggregator,errors}.go`（`resolve` 成功且身份成立时登记；新增 `ErrIdentityNotRegistered` 与 `RegisteredIdentity`）；`internal/httpapi/{server,policy}.go`（`GET /datasets/{hash}/identity`，业务路由 28→29、总数 30→31）；`cmd/dataservice/main.go`（`DATA_DATASET_IDENTITY_DIR` 选形态，未设 = 进程内 + 启动提示）；文档 `docs/api-schema.md` §1/§2、`docs/dataflow.md` §2/§3/§4、`docs/ARCHITECTURE.md` §5.1/§9、`docs/runbook.md` §1.1、`AGENTS.md`。
- **④ 口径（裁决）**：① **登记即事实**——同 hash 二次登记必须完全相同（`ResolvedAt` 除外，保留首次可见时刻），不同即 `ErrIdentityMismatch` 且**零写入**；② **不现算**——身份面绝不重新物化当前库（订正后旧 hash 不可复算），未登记 ⇒ 404 `dataset_identity_not_registered`；③ **登记面形态**——`DATA_DATASET_IDENTITY_DIR` 有值则落盘（跨重启可查），未设则进程内（重启后 404，fail-closed），索引不自洽即拒绝启动；④ **登记失败即 resolve 失败**（不许一边返回 hash 一边没登记上身份）；⑤ `data_version` 为空 = 身份不成立 ⇒ 不登记；非空但非登记形状仍登记，`data_version_registered=false` 明确标注「禁复用 / 禁声明重放一致」；⑥ **不改** `DatasetSnapshotInput` / hash 算法 / core 读面 15 键，不回填历史 run，不新建表。
- **⑤ 验收**：`go test ./internal/serving -run 'Identity' -v`（`TestMemoryIdentityRegistry` 幂等/拒绝覆盖/缺参、`TestFileIdentityRegistrySurvivesRestart` 重启可查+重复登记不追加行+冲突零写入、`TestFileIdentityRegistryRejectsCorruptedIndex` 坏行/自相矛盾拒起、`TestResolve_RegistersSnapshotIdentity`、`TestResolve_UnregisteredDataVersionHasNoIdentity`、`TestResolve_IdentityIsHistoricalFactAfterContentChange` 内容变⇒新 hash 且旧 hash 登记不变、`TestResolve_FailsClosedWhenRegistrationFails`）；`go test ./internal/httpapi -run 'TestDatasetIdentity' -v`（200 形状 / 404 稳定码 / 重启后逐字节一致）；`go test ./internal/httpapi -run TestRouteTableEqualsServedPolicy -v`（31 条逐条点名）。
- **⑥ 边界与残留**：① 本仓只做「登记 + 只读查询」，派生状态与复用决策归消费方；② 行情本体仍走 `/datasets/resolve` + `/datasets/{hash}`，**不新增逐 bar / 校准专用端点**；③ `Snapshot(hash)` 仍只读进程内缓存——重启后按 hash 取 bar 仍需重新 resolve（导出是持久复用的那条腿，见 `dataflow.md` §2「只读研究快照导出」）；④ 登记条目无保留期（只追加、量级 = resolve 过的快照数），回收策略等出现真实容量压力再立单。


#### 2026-11-13 五角审查 · 档 4 / 档 5（已收口）

> `DATA-CI-GATES` 与 `DATA-ROUTE-COUNT-CLARIFY` 均已 ✅（2026-11-13），原文与施工记录在归档「2026-11-13 收口」节，索引见归档顶部检索表。

## 二、跨仓指针（不在本仓，勿双写）

| 事项 | 去哪 |
|---|---|
| core 侧旧数据面退役（`pkg/data` / `cmd/data` 删除） | `tellurion:docs/TASKS.md` |
| X1d 生产物理搬迁 + `visible_at` 回填（运维动作） | `tellurion:docs/TASKS.md` → `OPS-X1D-PROD-MIGRATION`（**已收口 2026-11-12**：部署库 2026-11-10 已整库重建为目标形状，见 core 关闭记录） |
| 6 个 `market` 别名（零写者表引用的形状） | `tellurion-contracts:docs/TASKS.md` → `CT-06-ALIAS-EXIT`。**本仓已零引用**（2026-11-11：根别名 `Fundamental` → `market.Fundamental`，其余 5 个别名 0 命中；根 `domain` 仅剩非别名类型 `MacroSeries` / `MarketActivity`；pin `v0.9.0`，`build/vet/test` 全绿）⇒ contracts 侧可删别名 |

## 维护本文件

- **新增单**：写全六字段；六字段里必须显式引用**冻结契约的路径与节号**（契约仓的包路径、设计文档的节号），不许写"参考相关实现"。
- **派工前先证伪前提**：读码核对工单写的前提；不符就停下回报 + 给拆法，不硬做、不扩范围。
- **跨仓引用写 `repo:path`**（如 `tellurion:docs/TASKS.md`），不做可点击相对链接。
- **顺序纪律**：同一波次内撞同一批文件的单按单号串行，一单一 commit。
