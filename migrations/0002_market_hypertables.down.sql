-- 0002 的回滚脚本：**故意不可执行**（ADR-047 D5）。
--
-- TimescaleDB 没有"把 hypertable 无损变回普通表"的操作：删 hypertable 元数据或
-- 删 chunk 都会丢数据；本仓不接受"看起来回滚了"的脚本。合法回滚路径只有两条：
--   1. 用迁移前的备份还原；
--   2. 按演练过的步骤重建表并回灌（行数、抽样内容、EXPLAIN 计划三项复验）。
--
-- 用法（预期失败；失败即正确）：
--   psql "$DATABASE_URL" -v ON_ERROR_STOP=1 -f migrations/0002_market_hypertables.down.sql

DO $$
BEGIN
    RAISE EXCEPTION '0002_market_hypertables 不可逆：回滚 = 恢复迁移前备份或按演练重建表（ADR-047 D5）；本脚本有意拒绝执行，避免误把删 hypertable 元数据当成回滚';
END
$$;
