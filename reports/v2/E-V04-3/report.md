# E-V04-3 · hypertable 启动校验与查询计划（D-02 / `I-V04.P2`）

- **任务**：`DATA-V2-W1-HYPERTABLE-BOOT`（派单 `reports/v2-0-w1-dispatch-prep-2026-12-01.md` §D-02）
- **设计**：`tellurion-docs:docs/design/v2-0-implementation-design.md` §I-V04.P2；`ADR-047` D1/D3/D4/D5/D6
- **状态**：**已覆盖**（原 `UNCOVERED.md` 已删除；本条证据全部取自真 TimescaleDB，未用宿主原生 PG16 冒充）
- **产物**：`explain.txt`（`psql` 原文输出）、`mutation.log`（两条破坏验证，R-E 四要素）

## 1. 落地了什么

| 落点 | 内容 |
|---|---|
| `internal/timescale/ddl.go` | `Hypertables()` 声明清单（5 张 `market.*` 时序表）+ `Statements()` 幂等 `create_hypertable`（显式 `chunk_time_interval` / `if_not_exists` / `migrate_data`） |
| `internal/timescale/verify.go` | 启动门 `Boot()`：`pg_extension` 必须有 `timescaledb` 且版本 ≥ `MinVersion`（2.17.2），缺失/过低/不可解析/查询失败**都返回错误**，错误文本自带修复命令；`VerifyHypertables()` 返回清单里还不是 hypertable 的表 |
| `migrations/0002_market_hypertables.{sql,down.sql,verify.sql}` | 运维执行的三件套：up 建扩展 + 转 hypertable；down **故意不可执行**（ADR-047 D5：回滚 = 备份还原）；verify 逐表对拍分区列/分块间隔/chunk 数 |
| `internal/timescale/*_test.go` | 单测 6 组（含 `TestBootFailClosed`）+ 真库 2 组；与 `internal/schema` 的表形状、与 `migrations/0002` 的 SQL 双向对账 |

## 2. 载体（W1-02 钉版本容器）

| 项 | 值 |
|---|---|
| 容器 | `tellurion-timescale-verify`（compose project `tellurion-timescale`，与 `tellurion-next` 不共用端口/卷/网络） |
| 镜像 | `timescale/timescaledb:2.17.2-pg16`（digest 见 `tellurion:deploy/timescale-verify/pin.txt`） |
| 端口 | 只 `127.0.0.1:15433` |
| 库 | `v04_hypertable_test`（`TEMPLATE template0`，扩展由 0002 迁移创建）/ `v04_noext_test`（`TEMPLATE template0`，无扩展，用于 fail-closed 腿） |

## 3. 判据与结果（逐条对任务单验收项）

### 3.1 `[Q]` 扩展存在且版本达标 → **通过**

`explain.txt` §1：`timescaledb | 2.17.2`，服务端 `PostgreSQL 16.6`。
启动门实测两条腿：

- **有扩展**：`Boot()` 返回 `2.17.2`，与 W1-02 钉版本一致（`TestHypertableBootAndChunkExclusion` 断言 `version == MinVersion`）；
- **无扩展**（`v04_noext_test`，`pg_extension` 只有 `plpgsql`）：`Boot()` 返回错误，文本含
  `修复命令：psql "$DATABASE_URL" -c "CREATE EXTENSION IF NOT EXISTS timescaledb;"`，
  且 `VerifyHypertables()` 同样显式报错不假装通过（`TestBootFailsClosedOnBareDatabase`，日志原文见该用例 `-v` 输出）。

### 3.2 `[Q]` 目标表逐个是 hypertable → **通过**

`explain.txt` §2/§3/§8：

| 表 | 分区列 | 分块间隔 | status |
|---|---|---|---|
| `market.ohlcv_minute` | `ts` | 1 day | ok（10 chunk） |
| `market.realtime_quote` | `ts` | 1 day | ok |
| `market.ohlcv_daily_qfq` | `trade_date` | 30 days | ok |
| `market.global_ohlcv` | `trade_date` | 30 days | ok |
| `market.daily_basic` | `trade_date` | 30 days | ok |

### 3.3 `[Q]` `EXPLAIN` 出现 chunk exclusion → **通过**

`explain.txt` §5（计划期裁剪）：常量 1 小时窗口只扫 `_hyper_1_3_chunk` 一个 chunk；
§6（运行期排除，`prepare` + `force_generic_plan`）：`Chunks excluded during startup: 9`，
即 10 个日 chunk 里排掉 9 个，与 `timescaledb_information.chunks` 的总数对得上。

### 3.4 行数抽样 → **通过**

`explain.txt` §7：28800 行 / 2 只票（各 14400 行），`ts` 覆盖 2026-01-01 00:00 ~ 2026-01-10 23:59（10 天 → 10 个日 chunk）。

### 3.5 破坏验证 → **通过**

`mutation.log` 两条，四要素齐全：

1. 把 `verify.go` 的 fail-closed 改成 `return "", nil`（Warn 后继续）⇒ `TestBootFailClosed` 与
   `TestBootFailsClosedOnBareDatabase` 双红，exit 1；
2. 让 `ddl.go` 清单与 `migrations/0002` 漂移（删 `daily_basic`）⇒ `TestMigrationSQLMatchesDDL` 红，exit 1；
   还原后逐字节一致（SHA256 相同）并复跑 exit 0。

## 4. 清单为什么是这 5 张（可复核的判据）

入选三条：① 有明确时间轴列、行按时间追加；② **主键/唯一约束已包含该时间列**；③ 是观测流而非参考数据/报告期快照。

判据 ② 不是"保守起见"：2026-12-01 在验证容器上实测，对 `market.capital_flow`（`BIGSERIAL` 自增主键 +
`UNIQUE (symbol, trade_date, period)`）直接 `create_hypertable` 报

```
ERROR:  cannot create a unique index without the column "trade_date" (used in partitioning)
```

因此 `capital_flow` / `top_list` / `limit_up_pool` / `hot_search` / `market_activity`（自增主键）、
`news` / `announcements`（业务 id 主键）、`adjust_baseline_changes`（按 symbol 的部分唯一索引）、
`index_constituents` / `dividends` / `splits`（自增 id 主键）**不在本单**：它们要先改主键形状，属
`internal/schema` 的另一张单（本单边界明确"`market.go` 不改"）。
`trading_calendar` / `stock_fundamentals` / `stocks` / `sectors` / `stock_sector_map` 按判据 ③ 落选
（参考数据、报告期 upsert 快照、维度映射）。

## 5. 复跑步骤

```sh
# 1) 载体（W1-02 已落地；只碰 tellurion-timescale，不碰 tellurion-next）
tellurion/tools/verify-timescale.sh --check

# 2) 两个临时库（TEMPLATE template0：不带扩展，保证 fail-closed 腿真跑）
docker exec tellurion-timescale-verify psql -U postgres -d postgres -c \
  "CREATE DATABASE v04_hypertable_test TEMPLATE template0"
docker exec tellurion-timescale-verify psql -U postgres -d postgres -c \
  "CREATE DATABASE v04_noext_test TEMPLATE template0"

# 3) 单测 + 真库腿（无 DSN 时真库腿按约定 skip，不假绿）
export TIMESCALE_TEST_DSN=postgres://postgres:postgres@127.0.0.1:15433/v04_hypertable_test?sslmode=disable
export TIMESCALE_TEST_BARE_DSN=postgres://postgres:postgres@127.0.0.1:15433/v04_noext_test?sslmode=disable
go test ./internal/timescale -count=1 -v

# 4) 重新生成 explain.txt（与本次取证同一条脚本口径）
docker cp <本仓>/migrations/0002_market_hypertables.verify.sql tellurion-timescale-verify:/tmp/v04_verify.sql
docker exec tellurion-timescale-verify psql -U postgres -d v04_hypertable_test \
  -v ON_ERROR_STOP=1 -f /tmp/v04_verify.sql
```

覆盖率（带两个 DSN 真跑）：`go test ./internal/timescale -cover` → **95.0%**（包门槛 80%）。

## 6. 残留（如实，不写成"通过"）

1. **服务启动接线不在本条边界**：本单只交付 `internal/timescale` 的门与 DDL + 迁移脚本
   （派单 §D-02 边界 = 新增 `internal/timescale/{ddl,verify}.go` + `migrations/0002_*`，
   `internal/schema/market.go` 不改）。`cmd/dataservice` 尚未在启动时调用 `timescale.Boot`；
   在接线落地前，"宽表 boot 失败即进程退出"只由包的 fail-closed 语义与用例保证。
   重开条件：出现需要 V1 profile 的启动装配单（设计边 `I-V04.P2 → I-V16.P1` 的消费侧）。
2. **自增主键表未转**：`capital_flow` / `top_list` / `limit_up_pool` / `hot_search` / `market_activity`
   （及 `news` / `announcements` / `adjust_baseline_changes` / `index_constituents` / `dividends` / `splits`）
   需先改主键/唯一约束形状才能转 hypertable；属 `internal/schema` 的单，不在本条范围（见 §4 实测错误）。
3. **压缩与连续聚合未做**：vision V-04b 提"分区、压缩与连续聚合策略"，本条只落 hypertable 与分块间隔
   （D-02 完成项 1/2 的范围）；压缩策略与连续聚合需要新的单位与证据。
4. **生产迁移未演练**：ADR-047 D5 要求存量表迁移先在副本上验证耗时/锁/回滚。本证据在空库 + 合成样本上
   取得（28800 行）；真实存量库的 `migrate_data => TRUE` 演练属运维单，未做。
