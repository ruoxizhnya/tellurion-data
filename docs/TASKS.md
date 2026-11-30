---
status: active
last-verified: 2026-11-30
verified-by: 2026-11-30 v2 施工（`DATA-V2-READONLY-SNAPSHOT-EXPORT` ✅ 收口：`GET /datasets/{hash}/export` 只读 PIT 包，`export_id` = hash+as_of+格式，不可变/幂等，未引用 7 天清理；`DATA-V2-DATA-VERSION-SEMANTICS` ✅ 收口：`data_version` = 批次坐标 + 内容指纹 `<freq>:<水位>+n=<行数>#c=<16hex>`，四条用例 + 破坏验证；此前：2026-11-30 v2.0 台账收敛与 ODR-075 落账（`DATA-LISTING-WINDOWS` 按实测订正并归档；新立 `DATA-V2-DATA-VERSION-SEMANTICS` ⬜——C-2 已裁「入 hash」，本仓前置定义 `data_version` 语义并测「改一行则变」；`ADR-042` 已 Accepted（授权代裁）⇒ 新立 `DATA-V2-READONLY-SNAPSHOT-EXPORT` ⬜）；此前：2026-11-13 档 4/档 5 两单收口 ✅——`DATA-CI-GATES`：CI 起 `postgres:16` service + `pg_isready`，同注入 `DATA_TEST_DSN`/`DATABASE_URL`（临时库 `tellurion_data_test`，非部署库），库侧 **24 条**用例由 SKIP 转 PASS（带 DSN 364 PASS/4 SKIP，无 DSN 340 PASS/28 SKIP），迁移走测试自身唯一入口 `internal/schema.Statements()`（CI 不另跑外部脚本）；覆盖率门 **54%** = 本机隔离 PG 实测 **58.9%** - 5（5,142 条语句），**漏配 DSN 时实测 53.5% < 54 直接红**，删单文件最多掉 3.4 点（`internal/httpapi/sync_test.go` ⇒ 55.5%）故 5 点余量只防漂移、不充当单文件绊线（已写入 `AGENTS.md`）；`DATA-ROUTE-COUNT-CLARIFY`：实测 `routes()` **29 = 业务 27 + 探针 2**，`api-schema.md:4/:123` 两处口径统一并补「含/不含探针」说明与 29 的构成分解。此前：2026-11-13 五角审查档 4 立单（只立单不施工）——新立 `DATA-CI-GATES`；档 5 新立 `DATA-ROUTE-COUNT-CLARIFY`；此前：2026-11-12 `DATA-REFDATA-JOB-WRITE` 收口（主任授权）——D 段作业真跑两次（job `42545d54b42a0523` / `488b9d63617295cb`，各 `fetched=persisted=343`），部署库回读 total 5,923 / `delisted` 343 / `delist_date` 非 NULL 343 / `active` 5,580（跑前跑后一致）/ delisted 无日期 0，重跑总行数不变（幂等）⇒ ✅；约束核对表落 `db-schema.md` §9.8；核对发现的 `trading_calendar` 漂移由启动期受保护回填补齐（ADR-0009 追加「既有库回填路径」，`internal/schema/guard.go` + PG 用例），部署库实测 `ck_trading_calendar_exchange` 在位、`exchange.attnotnull=true`。此前： 2026-11-12 `DATA-REFDATA-JOB-WRITE` 收口批次（主任指令）——退市腿真源 E2E 打通（D 段 343 行、delist_date 写入、在市票无误标、重跑幂等，写面隔离在临时 schema）⇒ 代码/路径层 ✅；约束核对表落 `db-schema.md` §9.8（22 张表，21/21 一致 + 1 处非缺陷漂移）；**部署库灌 D 段未执行**（写操作需授权）⇒ 本单转 🔶、剩余一条运维腿。此前： 2026-11-12 挂起任务处置批次（主任指令）——`DATA-REFDATA-JOB-WRITE` 重开 ⬜ 并收窄（作业级写入已证明：stocks 7 次 / calendar 3 次成功；剩约束核对表 + 退市覆盖口径，delist_date 实测全 NULL）、`DATA-LISTING-WINDOWS` 前提订正（「具备实现条件」作废，前置=退市腿）、`DATA-TRANSPORT-MULTI` 前提订正（东财恒装配已接线，剩 Juchao/Xueqiu/Yahoo 未验收 + 路由未定）；其余四条 ⏸ 维持。此前： 2026-11-12 跨仓伞五腿——`X-LOW-CLEANUP`（登记分页口径不一致：`/api/evidence` 有 `offset`、`/api/sync/jobs` 只有 `limit`，当时只登记不改行为）、`X-DEP-BUMP-CONSUMERS`（kit `v0.2.0 → v0.5.0`、`go` 1.26.11、pgx 随 MVS 到 `v5.11.0`，CI 增 `govulncheck` 门，降版破坏验证复红、还原复绿；同日补 Dockerfile 工具链到 `golang:1.26.11-alpine`）、`X-AGENTS-DEPENDENCY-TABLE`（`AGENTS.md` §4 按实际 `go.mod` 订正 contracts v0.10.0 / kit v0.5.0 / pgx v5.11.0）、`X-CI-RACE-STATICCHECK`（CI 补 `-race` 与 `staticcheck`；存量 2 条按「先判死代码」清理：`yahooToFloat64` 与 `fakeExecutor.seenJob`；`-race` 用 Docker golang:1.26 全量跑通 EXIT=0）、`X-PROBE-NAMING`（`GET /healthz` 为规范名、`/health` 改过渡弃用别名：报文逐字节相同 + `Deprecation` / `Link` / `Warning` 三信号；路由总数按真实注册订正 28→29；真起服务双路径验证 `/healthz` 200 / `/health` 200 同报文 / `/readyz` 503；摘除前置条件与 core 两处消费者〔`tellurion:docker-compose.yml:160`、`tellurion:tools/local-stack.sh:82`，只记录不动〕见 `docs/api-schema.md` §1.1）；**同日收尾**：core 消费者清零 + e2e 转绿后摘除别名（路由 29→28，`/health` 现为 404，守卫 `TestHealthAliasIsRemoved`；e2e 复验在 core 侧）；同日新立并当日收口 `DATA-PAGINATION-ALIGN`（`/api/sync/jobs` 补 `offset` + `limit`/`offset` 回显，坏值一律 400 分表，`ORDER BY created_at DESC, id DESC` 稳定翻页；真 PG 分页不重不漏实证，见归档）；此前 2026-11-12 收口 `DATA-GRACEFUL-SHUTDOWN`（优雅停机 + 作业租约/心跳/stale 回收，见归档）并把 `DATA-INGEST-RAW` / `DATA-INDEX-CONSTITUENTS` 两条已完成项（外加作废、不计完成的 `DATA-FUNDAMENTALS-READ-PUBLIC`）移入归档，本表只留未做/挂起 —— `DATA-REFDATA-JOB-WRITE`（等真实 `TUSHARE_TOKEN` 部署）、`DATA-LISTING-WINDOWS`、`DATA-TRANSPORT-MULTI`、`DATA-MOOTDX`、`DATA-DIVIDENDS`、`DATA-SPLITS`、`DATA-MARKET-ACTIVITY` 均为 ⏸。此前 2026-11-11 W7 台账立单（A5 授权）——新立 2 条六字段单，证据坐标引 ODR-069/072（`tellurion-docs:docs/archive/odr/`）；`DATA-FUNDAMENTALS-READ-PUBLIC` 立单复核时实测前提已被主任 2026-11-12 归属裁决〔data `a454726` 删 `/fundamental` 读面 + core `c85abff` 建 `GET /api/fundamental/:symbol`〕取代，已标 ✅ 作废、不施工。此前 2026-11-11 文档对齐审计与迁移 —— ① 镜像名统一 `tellurion/data:${DATA_IMAGE_TAG:-latest}`；② contracts pin `v0.6.0 → v0.9.0`，6 个 `domain` 根别名本仓**零引用**（`internal/ingest/tushare_adapter.go` 的根别名 `Fundamental` 已改 `market.Fundamental`），`CT-06-ALIAS-EXIT` 本仓侧完成（`build/vet/test` 全绿）；③ ARCH 的 X0 复核为 ✅（core 已落 `dataset_snapshot_hash`）；④ 8 条剩余项均为 ⏸ 且重开条件仍准确；⑤ 2026-11-11 新登记 `DATA-LISTING-WINDOWS` ⏸（agent 已删除无服务的 listing-windows 客户端腿，见 `tellurion-agent:0eaed19`）。此前：2026-11-10 core 部署面同日修复（compose/e2e/k8s/checker 让 data-service 拿到 `DATABASE_URL` + `DATA_MARKET_SCHEMA`；四条破坏验证真做真还原；Docker daemon 不可达未跑容器腿）等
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

### DATA-V2-DATASET-HASH-PARITY · `dataset_snapshot_hash` 跨仓逐字节对齐（data 腿）[P1] ⬜

> 档 5（v2 门禁）· 互指：`tellurion:docs/TASKS.md` → `CORE-V2-P1A-DATASET-HASH-PARITY`（core 腿，同一单号）· 依赖：无（可独立开工，但**两侧必须同批合入**）

- **① 目标**：同一请求下 `/datasets/resolve` 回显的 `dataset_hash` 与 core 的 `quant.run_provenance.dataset_snapshot_hash` **逐字节相等**；同一份数据包在两侧只有一个身份。
- **② 上下文（实测，2026-11-30）**：`data_version` 分量已由 `DATA-V2-DATA-VERSION-SEMANTICS`（fc4f6dd）与 core `CORE-V2-P1A-DATA-VERSION-WIRING`（core 4000ca9）对齐；仍有两项差异：**`adjustment_basis`**（本仓是裸口径 `qfq`，core 是 `qfq+unpinned` 或 `qfq+snapshot@range_start;anchors=<摘要>`）、**`calendar_hash`**（两侧各取本仓日历）。因此今天两侧 hash 必然不等。
- **③ 要求**：① 与 core 同批选定口径路线（core 条目③ 的 A/B 两条），本仓只实现被选中的那一条；② 若选 B（映射规范），本仓需按规范归一 `adjustment_basis` 并在 resolve 响应的 `metadata` 里回显归一后的 `calendar_hash` 输入（或直接回显 hash）；③ 两侧差异必须可机械复现（同一请求 diff 出具体分量），不允许本仓单方面改写口径达成。
- **④ 约束与非目标**：不改 `data_version` 生成口径；不新建版本表 / Manifest；不重算已导出的 `export_id` 与既有 `dataset_hash` 的历史值（旧身份只在读面标注口径版本）。
- **⑤ 验收**：① 本仓新增对拍用例：同一请求的 `dataset_hash` 与 core 计算的 hash 逐字节相等（夹具里用 core 的 `DatasetSnapshotInput` 同源构造），并输出分量 diff；② 破坏验证：把 `adjustment_basis` 或 `calendar_hash` 改一位 ⇒ 用例红且 diff 指向该分量；③ 与 core 腿的对拍用例在 CI 里同批跑绿。
- **⑥ 边界**：`adjustment_basis` / `calendar_hash` 的**事实**分别归本仓与 `tellurion`；口径**规范**（若走 B）归 `tellurion-docs`；任一侧单独合入视为未完成。

### DATA-V2-RESOLVE-AUTH · `/datasets/resolve` 鉴权：可区分失败而非静默降级（data 腿）[P2] ⬜

> 档 5（v2 门禁）· 互指：`tellurion:docs/TASKS.md` → `CORE-V2-P1A-RESOLVE-AUTH`（core 腿，同一单号）· 依赖：无

- **① 目标**：开启服务 secret 后，`GET /datasets/resolve` 的未授权响应能被消费者**明确区分**于「版本未登记」：401/403 必须带可判定的错误码（如 `auth_required`），且 200 + 空 `metadata.data_version` 保持「未登记」语义。
- **② 上下文（实测，2026-11-30）**：core 的 resolve 取数口（`tellurion:cmd/analysis/wiring/dataset_version.go:51-56`）不带 `data_service.token`；core 把任何 resolve 错误统一映射成 `unregistered` + WARN（`tellurion:pkg/backtest/dataset_version.go:94-100`），于是「鉴权配错」与「本仓真的没登记版本」在留痕里长得一样。
- **③ 要求**：① 明确 `/datasets/resolve` 是否纳管 secret（现状与目标写进 `docs/api-schema.md`）；② 纳管时未授权返回 401 + 稳定错误码，响应体不得回显 token；③ 未登记版本仍走 200 + 空串，**不允许**用 401/404 表达「没有版本」。
- **④ 约束与非目标**：不改 core 的降级策略（归 core 腿）；不新增鉴权机制（复用既有 secret 校验）；不为该端点单独放行匿名。
- **⑤ 验收**：① `go test ./internal/httpapi -run TestResolveAuth` PASS（无 token ⇒ 401 + 码；有 token ⇒ 200）；② 未登记版本用例仍 200 + 空串；③ 破坏验证：把 401 改成 200 空串 ⇒ 用例红。
- **⑥ 边界**：鉴权实现与错误码归本仓；core 的「响亮失败 / 启动期探测」归 `CORE-V2-P1A-RESOLVE-AUTH`；两侧同批合入。

#### 2026-11-30 v2.0 门禁：本仓不新立单（附理由）

> 来源：`tellurion-docs:docs/design/v2-0-target-architecture.md` §4/§6/§9。本仓有目标增量（只读研究快照导出、按 S3 加日频宽度），但都**没有可开工条件**，故只登记判断，不立空单。

- **只读研究快照导出（`DATA-V2-READONLY-SNAPSHOT-EXPORT`）**：`ADR-042` 已于 2026-11-30 生效（授权代裁）；**✅ 2026-11-30 收口**——`GET /datasets/{hash}/export`（业务路由 27→28、总数 29→30），导出即 PIT（未来行 500 `export_pit_violation`）、`export_id` 不可变/幂等（异字节 500 `export_conflict`）、未登记版本显式标注、未引用对象 7 天回收、无对象存储时流式零落盘。原文与施工记录见归档。
- **数据版本进快照身份的 C-2 议题（已裁：入 hash，ODR-075 D2）**：本仓**不需要新端点**，但需要一条**前置语义单** `DATA-V2-DATA-VERSION-SEMANTICS`——`data_version` 必须由数据内容 / 批次派生、可复算、稳定。该单交付前，core 侧填进 hash 的版本号不可信。**✅ 2026-11-30 收口**（原文与施工记录见归档）。
- **P1c 退市标的**：本仓端点与退市数据（343 行）已具备，证据责任在 core（`tellurion:CORE-V2-P1C-DELISTED-UNIVERSE`），本仓不重复立单。
- **不做**：计算因子、写生产缓存、存回测结果（目标 §4 明写「不计算因子、不写生产缓存」）。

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
