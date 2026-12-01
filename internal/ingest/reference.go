package ingest

// 参考数据（reference data）的取数窄口。
//
// 为什么单开一个口，而不是往 `TushareTransport` 里加方法：`stocks` /
// `trading_calendar` / `index_constituents` 不是点位流——没有 `visible_at`、
// 不进 `ingest.data_points` 的 data_type 声明表。它们的落点是 C 集参照表，
// 写面是 upsert/整期替换（见 `store.ReferenceWriter`），而不是 `BulkInsert`
// 的闸门 + 幂等内容比对。
// 把两类语义塞进同一条接口，调用方就分不清「哪条路要过 visible_at 门」。
//
// 依赖方向仍是 `transport → ingest`：本文件只放类型与接口，不 import 具体传输。

import (
	"context"
	"time"

	"github.com/ruoxizhnya/tellurion-contracts/domain/market"
)

// TradingDay 是 `market.trading_calendar` 的一行。
//
// `Exchange` 是交易所代码（SSE / SZSE）；`Date` 为 UTC 零点的自然日，
// 与库里 `DATE` 列经 pgx 读出时的时区口径一致。
type TradingDay struct {
	Date         time.Time
	Exchange     string
	IsTradingDay bool
}

// IndexWeightRow 是一期快照里的一行成分。
//
// `Weight` 是可缺失的（`nil` = 源端本期**未披露**权重，见 ADR-0015）：这就把
// 「拿不到权重」与「权重真的是 0」分开在两处表达——前者 `nil`，后者 `&0`。
// 本仓不给 `float64` 留默认值，正是为了避免「0 被悄悄当缺失」（或反过来）。
type IndexWeightRow struct {
	Symbol string
	Weight *float64
}

// IndexWeightSnapshot 是 `index_weight` 的一期月末快照（`TradeDate` 为该期
// 发布日，`Rows` 是该期整张成分表）。
//
// 为什么要多期而不是只留最新一期：`market.index_constituents` 的
// `in_date/out_date` 只能靠相邻两期差分推导——只拿一期永远写不出「何时调出」。
type IndexWeightSnapshot struct {
	TradeDate time.Time
	Rows      []IndexWeightRow
}

// ConstituentInterval 是一条 `in_date/out_date` 区间行（差分后的写面形状）。
//
// 与契约的 `market.IndexConstituent` 的区别只在 `Weight` 的可缺失性：区间可能
// 「从未有过权重观测」（`nil`），把它折成 0 会让读面把未知读成「权重归零」。
type ConstituentInterval struct {
	IndexCode string
	Symbol    string
	InDate    time.Time
	OutDate   *time.Time
	Weight    *float64
}

// DailyBasic 是 `market.daily_basic` 的一行（Tushare `daily_basic` 的估值截面）。
//
// 与 `market.Fundamental` 的区别是**粒度**：这里每个交易日一个截面值，
// PIT 判据是 `trade_date`（收盘后可见），不是报告期/公告日。因此两者分表，
// 不共用唯一键（见 ADR-0012 追加节）。
type DailyBasic struct {
	Symbol  string
	Date    time.Time
	PE      *float64
	PETTM   *float64
	PB      *float64
	PS      *float64
	PSTTM   *float64
	DVRatio *float64
	TotalMV *float64
	CircMV  *float64
}

// ReferenceTransport 是参考数据同步依赖的取数面。
//
// `FetchStocks` 与 `TushareTransport` 上的同名方法逐字一致；重复声明而不是
// 嵌入，是为了让「参考数据同步」能独立于点位管线的接口演化——将来换源时
// 两条腿可以各自替换。
type ReferenceTransport interface {
	// FetchStocks 取交易所上市清单（listStatus 空 = 源端默认）。
	FetchStocks(ctx context.Context, exchange, listStatus string) ([]market.Stock, error)
	// FetchTradeCalendar 取 exchange 在 [start, end] 的日历；零值日期 = 不限。
	FetchTradeCalendar(ctx context.Context, exchange string, start, end time.Time) ([]TradingDay, error)
	// FetchIndexConstituents 取指数在 [start, end] 内最新一期成分（含权重）。
	//
	// 权重可缺失（`IndexWeightRow.Weight == nil` = 源端本期未披露，ADR-0015）；
	// 传输层不许把「没给」和「给了 0」折成同一个值。
	FetchIndexConstituents(ctx context.Context, indexCode string, start, end time.Time) (IndexWeightSnapshot, error)
	// FetchIndexWeightSnapshots 取指数在 [start, end] 内的**全部**月末快照。
	FetchIndexWeightSnapshots(ctx context.Context, indexCode string, start, end time.Time) ([]IndexWeightSnapshot, error)
}
