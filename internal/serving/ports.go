// Package serving 是「供给 Serving」限界上下文（`docs/ARCHITECTURE.md` §2.1）：
// 数据服务对外的**唯一面**（aggregator）。
//
// 一次 `Resolve` 做五件事，缺一不可：
//  1. 票池解析（按 `as_of` 解析，成分变更不进未来）；
//  2. 取数（按源频率读，15m 由 1m 聚合）；
//  3. 频率聚合（`internal/normalize.Aggregate`）；
//  4. PIT 过滤（`internal/normalize.VisibleAsOf`）；
//  5. 算 `dataset_snapshot_hash`（调 contracts 的唯一定义，本包不自己实现）。
//
// 可复现性红线：同输入必然同 hash、同字节；`as_of` 只决定可见上界，
// 它**不在冻结六分量里**（见 `Metadata.AsOf` 注释与 docs 的风险登记）。
package serving

import (
	"context"
	"time"

	"github.com/ruoxizhnya/tellurion-contracts/domain/market"
)

// UniverseRequest 是票池解析的输入。
//
// `AsOf` 必须透传：成分表会变，拿「今天的成分」跑三年前的回测就是幸存者
// 偏差（`tellurion:pkg/marketdata/board.go` 的 as-of 语义）。
type UniverseRequest struct {
	// Name 是票池名（如 "csi300"）；与 IndexCode / Symbols 三选一。
	Name string
	// IndexCode 是指数代码（如 "000300.SH"）；与 Name / Symbols 三选一。
	IndexCode string
	// Symbols 是显式票池（单 symbol 取数也走同一面，不另开逐 bar 端点）。
	Symbols []string
	// AsOf 是解析时点。
	AsOf time.Time
	// Today 是解析当日的墙钟日期（UTC），只用于给 PIT 判据封顶：as_of 晚于
	// 今天就是在问「未来属于哪些成分」，那份知识不存在，不能报 PIT 可用。
	//
	// 由**装配层**（aggregator）填，`store` 不读钟 —— 与 legacy 读面「as_of
	// 缺省值由 HTTP 层显式传入」同一口径。零值 = 未提供，此时不封顶。
	Today time.Time
}

// UniverseResolution 是票池解析结果。
//
// `PITEligible` 回答的是「这个票池能不能按 as_of 原样还原」：
//   - 显式 symbols：调用方给定、解析层不引入前视，恒 true；
//   - 指数：等于 `index_constituents` **是否已有派生区间**（存在 out_date 非空
//     行）且 `as_of ∈ [history_from, today]`。回填前该表只有单期快照
//     （in_date = 快照日、out_date 恒 NULL），按历史 as_of 解析等于拿今天的
//     成分冒充过去，那时为 false；DATA-INDEX-CONSTITUENTS-HISTORY 落库后由
//     `IndexConstituentCoverage` 自报，与 legacy 读面同一条判据。
//
// 即便 true，粒度也是**月末快照**：月内进出看不到。它在 `/datasets/resolve`
// 响应里以 `pit_eligible` 回给调用方，让「不能用于 PIT 回测」成为可判定的
// 字段，而不是文档里的一句话。
type UniverseResolution struct {
	Symbols     []string
	PITEligible bool
}

// UniverseResolver 解析票池（输入面，保留在本仓；不是取数面）。
type UniverseResolver interface {
	ResolveUniverse(ctx context.Context, req UniverseRequest) (UniverseResolution, error)
}

// TradingCalendar 返回窗口内的交易日轴（保序）。
//
// 它是 `calendar_hash` 的输入：日历补一个节假日而行情一个都没变时，
// 结果仍会变 —— 所以轴必须进 hash（QT-03 六分量之一）。
type TradingCalendar interface {
	TradingDays(ctx context.Context, from, to time.Time) ([]time.Time, error)
}

// DataVersioner 返回「这一版数据」的身份（供应商批次 / 表水位），
// 参与 `dataset_snapshot_hash`。
type DataVersioner interface {
	DataVersion(ctx context.Context, frequency market.Frequency) (string, error)
}

// BarSource 按源频率读行情。
//
// 频率口径：请求 15m 时 aggregator 读 1m 再聚合（15m 不物化）；请求 1d 时
// 直接读日线表（不从分钟合成，避免日线口径随分钟数据完整度漂移）。
type BarSource interface {
	// ReadBars 是**兼容读面**（G3 只读兼容端点用的那条）：不带 as_of 语义，
	// 返回窗口内全部行，可见时刻原样带回。PIT 判据不在这里，在 ReadBarsAsOf。
	ReadBars(ctx context.Context, symbols []string, from, to time.Time, frequency market.Frequency) ([]market.OHLCV, error)
	// ReadBarsAsOf 是**带 PIT 闸门的读面**（ADR-049 D1：可见性过滤的唯一执行点
	// 在 data 读面）。按 `knowledge_time <= as_of` 过滤，缺 knowledge_time 的行
	// 被排除并计数（见 PITReport）；as_of 零值 ⇒ 拒绝，不读墙钟。
	ReadBarsAsOf(ctx context.Context, symbols []string, from, to time.Time, frequency market.Frequency, asOf time.Time) (BarRead, error)
}

// PITReport 是一次读面过闸的计量。
//
// 「被挡下的行」必须可数（ADR-049 D4 / V-23）：静默丢行等于把「未声明的
// 可见性」当成「永远可见」。`Visible + Dropped()` 恒等于读面返回的行数。
type PITReport struct {
	// AsOf 是本次过闸用的观察时点（零值不可能出现在这里——零值在读面即被拒）。
	AsOf time.Time
	// Visible 是通过闸门的行数。
	Visible int
	// DroppedFuture 是 knowledge_time 晚于 as_of 被挡下的行数（正常的 PIT 行为）。
	DroppedFuture int
	// DroppedUnknown 是缺 knowledge_time 被挡下的行数（该行数据不可用）。
	DroppedUnknown int
}

// Dropped 返回被闸门挡下的总行数（两项之和）。
func (r PITReport) Dropped() int { return r.DroppedFuture + r.DroppedUnknown }

// BarRead 是一次带 PIT 闸门的读面结果：过闸后的行 + 计量。
type BarRead struct {
	Bars []market.OHLCV
	PIT  PITReport
}
