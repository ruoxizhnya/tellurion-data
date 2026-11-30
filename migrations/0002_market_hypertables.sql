-- 0002 · market.* 时序观测表转 TimescaleDB hypertable（ADR-047 D1/D4，I-V04.P2）
--
-- 归属：`market` schema 只有本仓写（docs/db-schema.md §1），hypertable 也由本仓建；
-- core 自持的 `market.index_daily` 与 `quant.*` 不在本脚本里（D4：每个 schema 只
-- 有一个 owner，不跨 schema 代建）。
--
-- 入选清单与判据见 `internal/timescale/ddl.go` 的 `Hypertables()`：本文件与 Go 侧
-- 由 `internal/timescale` 的守卫测试 `TestMigrationSQLMatchesDDL` 逐条对账
-- （表名 / 分区列 / 分块间隔），改一处不改另一处必红。
--
-- 前置（不满足就别跑，ADR-047 D5）：
--   1. 目标库已由本仓 DDL（`internal/schema.Statements()`，服务启动时执行）建过
--      `market` 表；本脚本只做物理形态转换，不建表、不改列；
--   2. 存量表已有行时：先在副本上演练 `migrate_data => TRUE` 的耗时与锁，生产执行
--      须有备份与维护窗口；
--   3. 扩展版本与部署钉版本一致（W1-02 的 `deploy/timescale-verify/pin.txt`：
--      2.17.2，本仓启动门门槛见 `internal/timescale.MinVersion`）。
--
-- 幂等：`if_not_exists => TRUE` + `migrate_data => TRUE`，可重复执行（已转过的表
-- 是 no-op，不会搬第二次数据）。
-- 回滚：`0002_market_hypertables.down.sql` **故意不可执行** —— 回滚以备份还原或
-- 演练过的表重建为准，不允许把删 hypertable 元数据当作无风险回滚（ADR-047 D5）。
--
-- 用法：psql "$DATABASE_URL" -v ON_ERROR_STOP=1 -f migrations/0002_market_hypertables.sql

BEGIN;

-- 扩展必须在建 hypertable 之前存在。这里只"确保存在"，不钉版本：钉版本靠部署
-- 与启动门（版本不符则服务拒绝启动），迁移脚本不擅自改扩展版本。
CREATE EXTENSION IF NOT EXISTS timescaledb;

-- 盘中高频：一天一个分块。
SELECT create_hypertable('market.ohlcv_minute', 'ts', chunk_time_interval => INTERVAL '1 day', if_not_exists => TRUE, migrate_data => TRUE);
SELECT create_hypertable('market.realtime_quote', 'ts', chunk_time_interval => INTERVAL '1 day', if_not_exists => TRUE, migrate_data => TRUE);

-- 日频观测：30 天一个分块。
SELECT create_hypertable('market.ohlcv_daily_qfq', 'trade_date', chunk_time_interval => INTERVAL '30 days', if_not_exists => TRUE, migrate_data => TRUE);
SELECT create_hypertable('market.global_ohlcv', 'trade_date', chunk_time_interval => INTERVAL '30 days', if_not_exists => TRUE, migrate_data => TRUE);
SELECT create_hypertable('market.daily_basic', 'trade_date', chunk_time_interval => INTERVAL '30 days', if_not_exists => TRUE, migrate_data => TRUE);

COMMIT;
