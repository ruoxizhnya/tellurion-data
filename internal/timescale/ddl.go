// Package timescale 把 `market` 的时序观测表钉成 TimescaleDB hypertable，
// 并提供启动期的扩展门（ADR-047 D1/D3/D4）。
//
// 边界（三条，越界即错）：
//  1. 本包只产出 `market.*` 的 `create_hypertable` 语句：表形状归
//     `internal/schema`（本单不改），`market.index_daily` 归 core，`quant.*`
//     一律不代建（ADR-047 D4：每个 schema 只有一个 owner）。
//  2. 本包不建表、不写数据、不改 `dataset_snapshot_hash` 六分量——hypertable
//     是物理存储形态，不改变逻辑内容与数据集身份（ADR-047 D2）。
//  3. 扩展缺失/版本不符时**返回错误**而不是降级（ADR-047 D3），修复命令随
//     错误文本一起打印，见 `verify.go`。
package timescale

import "fmt"

const (
	// ExtensionName 是唯一被认可的时间序列扩展名。
	ExtensionName = "timescaledb"

	// Domain 是本包唯一的语句作用 schema（ADR-047 D4：不跨 schema 代建）。
	Domain = "market"
)

// Hypertable 描述一张要转成 hypertable 的 `market` 表。
type Hypertable struct {
	// Table 是物理表名（schema 固定为 `Domain`）。
	Table string
	// TimeColumn 是分区列，必须是该表主键/唯一约束的一部分（TimescaleDB 硬
	// 要求：任何唯一索引都得含分区列，否则 `create_hypertable` 直接报错）。
	TimeColumn string
	// ChunkInterval 是分块间隔的 SQL interval 字面量（如 `1 day`）。
	ChunkInterval string
}

// Hypertables 返回本仓声明的 hypertable 清单。
//
// 入选判据三条，缺一不进（清单因此是可复核的，不是"看着像时序就加"）：
//  1. 有明确的时间轴列（`ts` / `trade_date`），行按时间追加、按时间窗口裁剪；
//  2. 主键或唯一约束**已经包含**该时间列 —— 本单只做物理形态转换，不改表形状；
//  3. 是观测流而不是参考数据或按报告期 upsert 的快照表。
//
// 按判据 2 落选的（时间列不在唯一约束里，须先改主键形状，属 `internal/schema`
// 的单）：`capital_flow` / `top_list` / `limit_up_pool` / `hot_search` /
// `market_activity`（BIGSERIAL 自增主键）、`news` / `announcements`（业务 id
// 主键）、`adjust_baseline_changes`（按 symbol 的部分唯一索引）、
// `index_constituents` / `dividends` / `splits`（自增 id 主键）。
// 2026-12-01 在 W1-02 验证容器上实测：对这类表直接 `create_hypertable` 会报
// `cannot create a unique index without the column "<时间列>" (used in partitioning)`。
//
// 按判据 3 落选的：`trading_calendar`（交易日历是参考数据）、
// `stock_fundamentals`（按报告期 upsert 的 PIT 快照，不是按时间追加的观测流）、
// `stocks` / `sectors` / `stock_sector_map`（维度/映射表）。
func Hypertables() []Hypertable {
	return []Hypertable{
		// 盘中高频：一天一个分块（A 股全市场约 1.2M 行/日）。
		{Table: "ohlcv_minute", TimeColumn: "ts", ChunkInterval: "1 day"},
		{Table: "realtime_quote", TimeColumn: "ts", ChunkInterval: "1 day"},
		// 日频观测：30 天一个分块（全市场约 10 万行/月，chunk 不至于碎成一片）。
		{Table: "ohlcv_daily_qfq", TimeColumn: "trade_date", ChunkInterval: "30 days"},
		{Table: "global_ohlcv", TimeColumn: "trade_date", ChunkInterval: "30 days"},
		{Table: "daily_basic", TimeColumn: "trade_date", ChunkInterval: "30 days"},
	}
}

// Statements 返回把 `Hypertables()` 落成 hypertable 的**有序幂等**语句。
//
// 三条约束写死在这里，不要"顺手简化"：
//   - `if_not_exists => TRUE`：重放安全（本仓 DDL 的唯一执行机制就是可重放）；
//   - `migrate_data => TRUE`：存量表已有行时也能转（空表上等价于普通转换），
//     生产执行仍须按 ADR-047 D5 先在副本上演练耗时与锁；
//   - `chunk_time_interval` 显式给值：不依赖扩展默认值，证据可复现。
func Statements() []string {
	out := make([]string, 0, len(Hypertables()))
	for _, h := range Hypertables() {
		out = append(out, fmt.Sprintf(
			"SELECT create_hypertable('%s.%s', '%s', chunk_time_interval => INTERVAL '%s', if_not_exists => TRUE, migrate_data => TRUE)",
			Domain, h.Table, h.TimeColumn, h.ChunkInterval))
	}
	return out
}
