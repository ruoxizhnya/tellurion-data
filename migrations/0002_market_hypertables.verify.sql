-- 0002 的执行后对拍：清单里的每张 market 表是否真是 hypertable、分区列对不对、
-- 分块间隔是什么。输出逐表一行，可直接贴进迁移记录。
--
-- 期望清单与 `internal/timescale/ddl.go` 的 Hypertables() 由守卫测试逐条对账；
-- status 为 `missing` / `time_column_mismatch` 都是失败（脚本本身不退出，靠人读
-- 或 CI 比对，`ON_ERROR_STOP` 只兜 SQL 错误）。
--
-- 用法：psql "$DATABASE_URL" -v ON_ERROR_STOP=1 -f migrations/0002_market_hypertables.verify.sql

WITH expected(table_name, time_column) AS (
    VALUES
        ('ohlcv_minute', 'ts'),
        ('realtime_quote', 'ts'),
        ('ohlcv_daily_qfq', 'trade_date'),
        ('global_ohlcv', 'trade_date'),
        ('daily_basic', 'trade_date')
),
actual AS (
    SELECT h.hypertable_name, d.column_name, d.time_interval, h.num_chunks
    FROM timescaledb_information.hypertables h
    JOIN timescaledb_information.dimensions d
      ON d.hypertable_schema = h.hypertable_schema
     AND d.hypertable_name = h.hypertable_name
    WHERE h.hypertable_schema = 'market'
)
SELECT e.table_name,
       e.time_column,
       CASE
           WHEN a.hypertable_name IS NULL THEN 'missing'
           WHEN a.column_name <> e.time_column THEN 'time_column_mismatch'
           ELSE 'ok'
       END AS status,
       a.time_interval,
       a.num_chunks
FROM expected e
LEFT JOIN actual a ON a.hypertable_name = e.table_name
ORDER BY e.table_name;
