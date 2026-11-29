---
status: active
last-verified: 2026-11-30
verified-by: 2026-11-30 v2.0 台账收敛与 ODR-075 落账（`DATA-LISTING-WINDOWS` 按实测订正并归档；新立 `DATA-V2-DATA-VERSION-SEMANTICS` ⬜——C-2 已裁「入 hash」，本仓前置定义 `data_version` 语义并测「改一行则变」；`ADR-042` 已 Accepted（授权代裁）⇒ 新立 `DATA-V2-READONLY-SNAPSHOT-EXPORT` ⬜）；此前：2026-11-13 档 4/档 5 两单收口 ✅——`DATA-CI-GATES`：CI 起 `postgres:16` service + `pg_isready`，同注入 `DATA_TEST_DSN`/`DATABASE_URL`（临时库 `tellurion_data_test`，非部署库），库侧 **24 条**用例由 SKIP 转 PASS（带 DSN 364 PASS/4 SKIP，无 DSN 340 PASS/28 SKIP），迁移走测试自身唯一入口 `internal/schema.Statements()`（CI 不另跑外部脚本）；覆盖率门 **54%** = 本机隔离 PG 实测 **58.9%** - 5（5,142 条语句），**漏配 DSN 时实测 53.5% < 54 直接红**，删单文件最多掉 3.4 点（`internal/httpapi/sync_test.go` ⇒ 55.5%）故 5 点余量只防漂移、不充当单文件绊线（已写入 `AGENTS.md`）；`DATA-ROUTE-COUNT-CLARIFY`：实测 `routes()` **29 = 业务 27 + 探针 2**，`api-schema.md:4/:123` 两处口径统一并补「含/不含探针」说明与 29 的构成分解。此前：2026-11-13 五角审查档 4 立单（只立单不施工）——新立 `DATA-CI-GATES`；档 5 新立 `DATA-ROUTE-COUNT-CLARIFY`；此前：2026-11-12 `DATA-REFDATA-JOB-WRITE` 收口（主任授权）——D 段作业真跑两次（job `42545d54b42a0523` / `488b9d63617295cb`，各 `fetched=persisted=343`），部署库回读 total 5,923 / `delisted` 343 / `delist_date` 非 NULL 343 / `active` 5,580（跑前跑后一致）/ delisted 无日期 0，重跑总行数不变（幂等）⇒ ✅；约束核对表落 `db-schema.md` §9.8；核对发现的 `trading_calendar` 漂移由启动期受保护回填补齐（ADR-0009 追加「既有库回填路径」，`internal/schema/guard.go` + PG 用例），部署库实测 `ck_trading_calendar_exchange` 在位、`exchange.attnotnull=true`。此前： 2026-11-12 `DATA-REFDATA-JOB-WRITE` 收口批次（主任指令）——退市腿真源 E2E 打通（D 段 343 行、delist_date 写入、在市票无误标、重跑幂等，写面隔离在临时 schema）⇒ 代码/路径层 ✅；约束核对表落 `db-schema.md` §9.8（22 张表，21/21 一致 + 1 处非缺陷漂移）；**部署库灌 D 段未执行**（写操作需授权）⇒ 本单转 🔶、剩余一条运维腿。此前： 2026-11-12 挂起任务处置批次（主任指令）——`DATA-REFDATA-JOB-WRITE` 重开 ⬜ 并收窄（作业级写入已证明：stocks 7 次 / calendar 3 次成功；剩约束核对表 + 退市覆盖口径，delist_date 实测全 NULL）、`DATA-LISTING-WINDOWS` 前提订正（「具备实现条件」作废，前置=退市腿）、`DATA-TRANSPORT-MULTI` 前提订正（东财恒装配已接线，剩 Juchao/Xueqiu/Yahoo 未验收 + 路由未定）；其余四条 ⏸ 维持。此前： 2026-11-12 跨仓伞五腿——`X-LOW-CLEANUP`（登记分页口径不一致：`/api/evidence` 有 `offset`、`/api/sync/jobs` 只有 `limit`，当时只登记不改行为）、`X-DEP-BUMP-CONSUMERS`（kit `v0.2.0 → v0.5.0`、`go` 1.26.11、pgx 随 MVS 到 `v5.11.0`，CI 增 `govulncheck` 门，降版破坏验证复红、还原复绿；同日补 Dockerfile 工具链到 `golang:1.26.11-alpine`）、`X-AGENTS-DEPENDENCY-TABLE`（`AGENTS.md` §4 按实际 `go.mod` 订正 contracts v0.10.0 / kit v0.5.0 / pgx v5.11.0）、`X-CI-RACE-STATICCHECK`（CI 补 `-race` 与 `staticcheck`；存量 2 条按「先判死代码」清理：`yahooToFloat64` 与 `fakeExecutor.seenJob`；`-race` 用 Docker golang:1.26 全量跑通 EXIT=0）、`X-PROBE-NAMING`（`GET /healthz` 为规范名、`/health` 改过渡弃用别名：报文逐字节相同 + `Deprecation` / `Link` / `Warning` 三信号；路由总数按真实注册订正 28→29；真起服务双路径验证 `/healthz` 200 / `/health` 200 同报文 / `/readyz` 503；摘除前置条件与 core 两处消费者〔`tellurion:docker-compose.yml:160`、`tellurion:tools/local-stack.sh:82`，只记录不动〕见 `docs/api-schema.md` §1.1）；**同日收尾**：core 消费者清零 + e2e 转绿后摘除别名（路由 29→28，`/health` 现为 404，守卫 `TestHealthAliasIsRemoved`；e2e 复验在 core 侧）；同日新立并当日收口 `DATA-PAGINATION-ALIGN`（`/api/sync/jobs` 补 `offset` + `limit`/`offset` 回显，坏值一律 400 分表，`ORDER BY created_at DESC, id DESC` 稳定翻页；真 PG 分页不重不漏实证，见归档）；此前 2026-11-12 收口 `DATA-GRACEFUL-SHUTDOWN`（优雅停机 + 作业租约/心跳/stale 回收，见归档）并把 `DATA-INGEST-RAW` / `DATA-INDEX-CONSTITUENTS` 两条已完成项（外加作废、不计完成的 `DATA-FUNDAMENTALS-READ-PUBLIC`）移入归档，本表只留未做/挂起 —— `DATA-REFDATA-JOB-WRITE`（等真实 `TUSHARE_TOKEN` 部署）、`DATA-LISTING-WINDOWS`、`DATA-TRANSPORT-MULTI`、`DATA-MOOTDX`、`DATA-DIVIDENDS`、`DATA-SPLITS`、`DATA-MARKET-ACTIVITY` 均为 ⏸。此前 2026-11-11 W7 台账立单（A5 授权）——新立 2 条六字段单，证据坐标引 ODR-069/072（`tellurion-docs:docs/archive/odr/`）；`DATA-FUNDAMENTALS-READ-PUBLIC` 立单复核时实测前提已被主任 2026-11-12 归属裁决〔data `a454726` 删 `/fundamental` 读面 + core `c85abff` 建 `GET /api/fundamental/:symbol`〕取代，已标 ✅ 作废、不施工。此前 2026-11-11 文档对齐审计与迁移 —— ① 镜像名统一 `tellurion/data:${DATA_IMAGE_TAG:-latest}`；② contracts pin `v0.6.0 → v0.9.0`，6 个 `domain` 根别名本仓**零引用**（`internal/ingest/tushare_adapter.go` 的根别名 `Fundamental` 已改 `market.Fundamental`），`CT-06-ALIAS-EXIT` 本仓侧完成（`build/vet/test` 全绿）；③ ARCH 的 X0 复核为 ✅（core 已落 `dataset_snapshot_hash`）；④ 8 条剩余项均为 ⏸ 且重开条件仍准确；⑤ 2026-11-11 新登记 `DATA-LISTING-WINDOWS` ⏸（agent 已删除无服务的 listing-windows 客户端腿，见 `tellurion-agent:0eaed19`）。此前：2026-11-10 core 部署面同日修复（compose/e2e/k8s/checker 让 data-service 拿到 `DATABASE_URL` + `DATA_MARKET_SCHEMA`；四条破坏验证真做真还原；Docker daemon 不可达未跑容器腿）等
---

# TASKS — tellurion-data 未完成项

> **归档说明（2026-11-11）**：本文件已瘦身为「只装未做的事」。2026-11-10 及以前已收口（✅）的任务原文、施工记录、验收输出与破坏验证，已逐字移入 [`docs/archive/tasks-archive-2026-11.md`](archive/tasks-archive-2026-11.md)；该文件顶部有「检索索引」表（ID / 标题 / 收口日期 / commit / 证据链接）。检索：`grep -n "<任务ID或commit>" docs/archive/tasks-archive-2026-11.md`。
>
> 状态：`⬜ 待做` / `🔶 进行中` / `⛔ 阻塞（有未解除前置）` / `⏸ 挂起（外部依赖或已裁决暂不实施；**不计入开放项**，重开须另立单并满足该条「重开条件」）` / `✅ 完成（附日期，随即移入归档）`

## 一、未做 / 挂起 / 外部依赖

> 本节 = 本轮（2026-11-11）台账重整时登记 / 承接的挂起项。此前已收口单的正文与施工记录全部在归档文件里；2026-11-12 收口的单（`DATA-GRACEFUL-SHUTDOWN`、`DATA-INGEST-RAW`、`DATA-INDEX-CONSTITUENTS`、`DATA-FUNDAMENTALS-READ-PUBLIC`（作废，不计完成）、`DATA-PAGINATION-ALIGN`、`DATA-REFDATA-JOB-WRITE`）已移入归档的「2026-11-12 收口」节。

### DATA-LISTING-WINDOWS · point-in-time 上市/退市窗口 [P3] ✅ 2026-11-30 事实订正收口（已实装并已有消费者）

> **订正（2026-11-30）**：原文写「今天没有任何服务提供」「仍 ⏸ 的原因是没有消费者」，**两处均与代码不符**，已按实测订正并收口（原文与逐条订正移入 [`docs/archive/tasks-archive-2026-11.md`](archive/tasks-archive-2026-11.md#DATA-LISTING-WINDOWS)）。
> **实测**：`GET /api/v1/stocks/listing-windows` 已实装（`internal/httpapi/server.go:155`、`internal/httpapi/policy.go:50-52`、`internal/store/reference.go:56-65`、`internal/httpapi/listing_windows_pg_test.go`）；消费者是 **core**（`tellurion:cmd/analysis/main.go:86-112,151-155` 启动期与 walk-forward 注入，偏差标记读面 `tellurion:cmd/analysis/handlers_listing_status.go`），不是 agent（agent 腿已于 2026-11-11 主动删除，属设计变更，不是缺消费者）。
> **数据前提**：`market.stocks` 的 `delist_date` 已有真实覆盖（2026-11-12 起 343 行，`DATA-REFDATA-JOB-WRITE`）。
> **仍缺（不影响本条收口，归 `CORE-V2-P1C-DELISTED-UNIVERSE`）**：「一次真实 run 里退市票确实进池」的整链证据在 core 侧，本仓端点不承担。

### DATA-TRANSPORT-MULTI · 传输多门（Juchao/Xueqiu/Yahoo 未验收，多门路由未定）[P2] ⏸

- **① 目标**：把「多门传输」从代码在仓里、实际只有一门在跑的状态交代清楚，并给每门一个可判定的重开条件。
- **② 上下文（2026-11-12 实测订正）**：已接线的门有三门——Tushare（`TUSHARE_TOKEN` 有值）、东财（**恒装配**，`cmd/dataservice/main.go:325-332`；原「未接线」表述作废）、Alpha Vantage（`ALPHA_VANTAGE_KEY` 有值才启用）。Juchao / Xueqiu / Yahoo 自带默认端点、connector 恒启用但**无真取数验收**；Mootdx 无实现（见 `DATA-MOOTDX`）。多门路由 / 优先级 / 去重口径未定。
- **③ 要求**：重开某门时——① 接入装配与健康检查；② 与 Tushare 同形状的 fail-closed 与数据质量闸；③ 一门一条契约测试 + 一次真取数；④ 写清多门路由/优先级/去重口径。
- **④ 约束与非目标**：不为「门多」而接门；不给未验证的 connector 发「已支持」表述。
- **⑤ 验收**：每门有独立可复现的真取数记录与失败语义。
- **⑥ 边界**：传输实现与装配；数据源授权与凭据归运维。
- **重开条件**：Tushare 之外出现明确的第二数据源需求（容灾 / 字段互补 / 额度）。

### DATA-MOOTDX · Mootdx 传输 [P2] ⏸

- **① 目标**：补齐 TDX 传输门。
- **② 上下文**：`Transports.Mootdx` 是空接口，需 TDX TCP 协议实现与可用数据源；当前仅 Tushare 一门真装配。
- **③ 要求**：实现 TCP 协议适配 + 声明 + 至少一条契约测试；与 Tushare 同形状的 fail-closed。
- **④ 约束与非目标**：不自造协议；不绕过数据源授权。
- **⑤ 验收**：真连一次取数成功 + 断连失败语义。
- **⑥ 边界**：传输实现；多门路由策略另行决定。
- **重开条件**：拿到可用的 TDX 数据源与授权。

### DATA-DIVIDENDS · `dividends` 零写者 [P3] ⏸

- **② 上下文**：表在 schema 内但无 writer（`docs/db-schema.md` §9 零写者清单）。
- **重开条件**：出现分红/送转的消费方（复权因子或回测现金流）。
- **④ 约束**：不为了「填表」而写无消费者的数据。

### DATA-SPLITS · `splits` 零写者 [P3] ⏸

- **② 上下文**：同 `DATA-DIVIDENDS`，零写者。
- **重开条件**：复权因子改为自算、或以拆股事件驱动持仓调整。

### DATA-MARKET-ACTIVITY · `market_activity` 零写者 [P3] ⏸

- **② 上下文**：表在 schema 内但无 writer；原 `pkg/marketdata` 的有库用例依赖它，已由 `tellurion` 侧形状镜像夹具替代。
- **重开条件**：出现市场宽度/情绪类指标需求。

#### 2026-11-30 v2.0 门禁：本仓不新立单（附理由）

> 来源：`tellurion-docs:docs/design/v2-0-target-architecture.md` §4/§6/§9。本仓有目标增量（只读研究快照导出、按 S3 加日频宽度），但都**没有可开工条件**，故只登记判断，不立空单。

- **只读研究快照导出**：`ADR-042` 已于 2026-11-30 生效（授权代裁），本仓立 `DATA-V2-READONLY-SNAPSHOT-EXPORT` ⬜（边界：不可变、无生产能力、`data_version` 单一口径、导出即 PIT）。
- **数据版本进快照身份的 C-2 议题（已裁：入 hash，ODR-075 D2）**：本仓**不需要新端点**，但需要一条**前置语义单** `DATA-V2-DATA-VERSION-SEMANTICS`——`data_version` 必须由数据内容 / 批次派生、可复算、稳定。该单交付前，core 侧填进 hash 的版本号不可信。
- **P1c 退市标的**：本仓端点与退市数据（343 行）已具备，证据责任在 core（`tellurion:CORE-V2-P1C-DELISTED-UNIVERSE`），本仓不重复立单。
- **不做**：计算因子、写生产缓存、存回测结果（目标 §4 明写「不计算因子、不写生产缓存」）。

### DATA-V2-DATA-VERSION-SEMANTICS · 定义 `data_version` 语义并测「改一行则变」 [P1] ⬜

> 档 5（v2 门禁前置）· 来源：v2 目标 §5.1（hash 标识输入）+ ODR-075 D2 · 依赖：无（前置单，core 的 C-2 施工等它）

- **① 目标**：把 `/datasets/resolve` 已返回的 `metadata.data_version`（形如 `1d:2025-12-31+n=9780`）从「一个值」变成「一个**有定义、可复算、稳定**的坐标」，使 core 把它填进 `dataset_snapshot_hash` 后「同 hash ⇒ 同数据版本」成立。
- **② 上下文（实测）**：`internal/serving/aggregator.go:138-149` 已把该值直接填进 `contracts.DatasetSnapshotInput.DataVersion` 并参与 data 侧 `dataset_hash`；但语义未成文（内容派生？日切水位？`n=` 是什么？），也没有「内容变则值变」的测试。core 侧同期留空，导致两侧 hash 必然不一致。
- **③ 要求**：① 定义语义：**由数据内容 / 批次派生**（不是查询时刻、不是日切时间戳），同数据两次查询同值；② 明确分段含义（频率 / 水位日期 / `n=` 的计数口径）；③ 补两条测试：同数据两次 resolve 同值；改一行行情或票池变化 ⇒ 值变；④ 写进 `docs/dataflow.md` 或 API 语义段，并与 core 的填写口径对齐（缺失时 core 标「未登记」）。
- **④ 约束与非目标**：不改路由形状、不改 `DatasetSnapshotInput`；**不做** hash 计算与编码（归 contracts / core）。
- **⑤ 验收**（可机械执行）：① `go test ./internal/serving -run 'TestDataVersion_StableAcrossResolves|TestDataVersion_ChangesOnRowEdit|TestDataVersion_ChangesOnUniverseEdit' -count=1` PASS（同数据两次同值；改一行 ⇒ 变；票池变 ⇒ 变）；② `go test ./internal/serving -run TestDataVersion_NotTimeDerived -count=1` PASS（把时钟推进 1 天、数据不变 ⇒ 值不变）；③ 语义写进 `docs/dataflow.md`（或 API 语义段）并被 `docs/api-schema.md` 引用；④ 破坏验证：把 version 实现临时换成 `time.Now()` / 日切日期 ⇒ ① 的「稳定」与 ② 红。
- **⑥ 边界**：语义、稳定性和本仓测试在本仓；hash 编码归 `tellurion-contracts`，填空与护栏归 `tellurion`（`CORE-V2-P1A-REPLAY-BITWISE`）。

### DATA-V2-READONLY-SNAPSHOT-EXPORT · 只读研究快照导出（复用 PIT 与快照身份） [P2] ⬜

> 档 5（v2 门禁）· 来源：v2 目标 §4·data + `ADR-042`（D2/D6/D7/D10）· 依赖：`DATA-V2-DATA-VERSION-SEMANTICS`（导出物必须带可信的 `data_version`）

- **① 目标**：给研究 / 分析侧一份**不可变、只读、无生产能力**的数据快照导出，身份复用 `dataset_snapshot_hash` 六项，不新建 Manifest、不产生第二套身份。
- **② 上下文（实测）**：本仓已有 `/datasets/resolve`（快照身份 + `metadata.data_version`）与 `/datasets/{hash}` 读面，`internal/serving/aggregator.go:138-149` 已按六项算 `dataset_hash`；**没有**导出面（bundle / 流式下载）。
- **③ 要求（ADR-042 的硬约束）**：① 导出内容 = 一次 resolve 的持久化，带每行 `visible_at` 与包的 `as_of`；② 包内出现 `visible_at > as_of` 的行 ⇒ **导出失败**（不静默丢弃）；③ `data_version` 与生产同算法同值，未定语义前标「未登记」；④ 未被引用的导出物 **7 天**清理，被引用则随引用 run 的保留期（`CORE-RESULT-RETENTION`）；⑤ 宿主机无对象存储时**流式导出、服务端零落盘**，不因缺基础设施阻塞；⑥ 导出物不可变：内容相同命中同一 `export_id`，不同 `as_of` 就是不同包。
- **④ 约束与非目标**：不写生产库 / 生产缓存、不注册为可交易或可选包资产、不做因子计算、不存回测结果；**不新增数据库表**（研究区用现有对象存储或流式）。
- **⑤ 验收**（可机械执行）：① `go test ./internal/httpapi -run 'TestSnapshotExport_FutureRowRejected|TestSnapshotExport_ImmutableAndIdempotent|TestSnapshotExport_UnregisteredVersionLabeled' -count=1` PASS；② 导出包逐项可验：含六项身份 + `as_of` + 每行 `visible_at`，且 `sha256(bundle)` 在两次同请求下相等；③ 破坏验证：夹具塞入 `visible_at > as_of` 的行 ⇒ ① 的第一条红（导出失败且错误码明确）；把 `data_version` 改成随机值 ⇒ 「同请求两次命中同一对象」红；④ 清理策略：未被引用对象 7 天后被回收（可用 `--as-of` 注入时间测试，不依赖真实等待）。
- **⑥ 边界**：导出面与清理策略在本仓；引用关系记在 core provenance / orchestration 证据坐标；粗筛消费归 `tellurion-agent`（受 `ADR-042` D11 触发度量约束）。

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
