package store

import (
	"context"
	"fmt"
	"time"

	"github.com/ruoxizhnya/tellurion-contracts/domain/market"

	"tellurion-data/internal/serving"
)

// 本文件实现 `serving.LegacyReader` 的参考数据半边（G3 只读兼容面）。
//
// 表归属（如实登记，见 `docs/TASKS.md` SVC-DATA-G3 与 K3）：
//   - `stocks` / `index_constituents` 的 DDL 在本仓 `internal/schema`；
//   - `stock_fundamentals` 不归本仓（2026-11-12 归属裁决）：它的 DDL 在 core 的
//     `pkg/storage/postgres.go`，写者/读者都在 core。本仓**不再读它**，也不补
//     空表；基本面读面是 core 的 `/api/fundamental/{symbol}`。

// Stocks 实现 `serving.LegacyReader`：股票列表（exchange 为空 = 全市场）。
//
// `market_cap` **不** COALESCE 成 0（contracts v0.17.0，AD-7）：`NULL` 是「拿不到」
// （次新股 / 停牌 / 缺源），0 是「市值真的为 0」；折成 0 会让加权计算拿到一个
// 不存在的观测值。`NULL` 读出即 nil。
func (s *Store) Stocks(ctx context.Context, exchange string) ([]market.Stock, error) {
	sql := `SELECT t.symbol, t.name, t.exchange, COALESCE(t.industry, ''),
			t.market_cap, t.list_date, COALESCE(t.status, 'active'),
			t.delist_date
		FROM ` + s.table("stocks") + ` t`
	args := []any{}
	if exchange != "" {
		sql += ` WHERE t.exchange = $1`
		args = append(args, exchange)
	}
	sql += ` ORDER BY t.symbol`

	out := make([]market.Stock, 0, 256)
	err := s.scanAll(ctx, sql, args, func(rows Rows) error {
		var (
			stock     market.Stock
			marketCap *float64
			listDate  *time.Time
			delistDay *time.Time
		)
		if err := rows.Scan(&stock.Symbol, &stock.Name, &stock.Exchange, &stock.Industry,
			&marketCap, &listDate, &stock.Status, &delistDay); err != nil {
			return err
		}
		stock.MarketCap = marketCap
		stock.ListDate = deref(listDate)
		stock.DelistDate = delistDay
		out = append(out, stock)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("store: read stocks: %w", err)
	}
	return out, nil
}

// ListingWindows 实现 `serving.LegacyReader`：全市场上市/退市窗口。
//
// tradeDate 为零值 = 全市场；非零 = 只返回当日仍在市的票。「在市」与 core
// `pkg/backtest.ListingWindow.IsListed` 同口径：`list_date <= tradeDate <=
// delist_date`（退市日当天仍算在市）；`list_date IS NULL` 不做左端过滤。
//
// 这条读面存在的原因：core 的 `SetListingWindows` 需要一份可判定的上市/退市
// 日历，否则幸存者偏差修正不生效（台账 `CORE-LISTING-SEED-UNWIRED`）。该接线
// 已于 core 落地：`cmd/analysis/main.go:86-112`（启动期注入）与
// `:151-155`（walk-forward 窗口引擎共用同一份日历），本注释原写「真实 run 里
// 没有调用者」已过时（2026-11-30 订正）。退市票必须从 `stocks` 全量里来，
// 不能只读在市清单。
func (s *Store) ListingWindows(ctx context.Context, tradeDate time.Time) ([]serving.ListingWindow, error) {
	sql := `SELECT t.symbol, t.list_date, t.delist_date, COALESCE(t.status, 'active')
		FROM ` + s.table("stocks") + ` t`
	args := []any{}
	if !tradeDate.IsZero() {
		sql += ` WHERE (t.list_date IS NULL OR t.list_date <= $1)
			AND (t.delist_date IS NULL OR t.delist_date >= $1)`
		args = append(args, utcDate(tradeDate))
	}
	sql += ` ORDER BY t.symbol`

	out := make([]serving.ListingWindow, 0, 256)
	err := s.scanAll(ctx, sql, args, func(rows Rows) error {
		var (
			w        serving.ListingWindow
			listDate *time.Time
		)
		if err := rows.Scan(&w.Symbol, &listDate, &w.DelistDate, &w.Status); err != nil {
			return err
		}
		w.ListDate = deref(listDate)
		w.Delisted = w.DelistDate != nil
		out = append(out, w)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("store: read listing windows: %w", err)
	}
	return out, nil
}

// LatestTradeDate 实现 `serving.LegacyReader`：库内日线的最新交易日。
//
// `MAX(trade_date)` 走 `(symbol, trade_date)` 主键的前缀之外的分支，但这是
// 运维读面（低频），不值得为它加一条额外索引；`found=false`（空表）不报错。
func (s *Store) LatestTradeDate(ctx context.Context) (time.Time, bool, error) {
	sql := `SELECT MAX(trade_date) FROM ` + s.table("ohlcv_daily_qfq")

	var (
		day   *time.Time
		found bool
	)
	err := s.scanAll(ctx, sql, nil, func(rows Rows) error {
		if err := rows.Scan(&day); err != nil {
			return err
		}
		found = day != nil
		return nil
	})
	if err != nil {
		return time.Time{}, false, fmt.Errorf("store: read latest trade date: %w", err)
	}
	if !found {
		return time.Time{}, false, nil
	}
	return utcDate(*day), true, nil
}

// Stock 实现 `serving.LegacyReader`：按代码取单只，found=false 即库里没有。
func (s *Store) Stock(ctx context.Context, symbol string) (market.Stock, bool, error) {
	sql := `SELECT t.symbol, t.name, t.exchange, COALESCE(t.industry, ''),
			t.market_cap, t.list_date, COALESCE(t.status, 'active'),
			t.delist_date
		FROM ` + s.table("stocks") + ` t
		WHERE t.symbol = $1
		LIMIT 1`

	var (
		stock     market.Stock
		found     bool
		marketCap *float64
		listDate  *time.Time
		delistDay *time.Time
	)
	err := s.scanAll(ctx, sql, []any{symbol}, func(rows Rows) error {
		if err := rows.Scan(&stock.Symbol, &stock.Name, &stock.Exchange, &stock.Industry,
			&marketCap, &listDate, &stock.Status, &delistDay); err != nil {
			return err
		}
		stock.MarketCap = marketCap
		stock.ListDate = deref(listDate)
		stock.DelistDate = delistDay
		found = true
		return nil
	})
	if err != nil {
		return market.Stock{}, false, fmt.Errorf("store: read stock %s: %w", symbol, err)
	}
	return stock, found, nil
}

// IndexConstituents 实现 `serving.LegacyReader`：asOf 当日生效的成分。
//
// 区间是半开的 `[in_date, out_date)`：out_date 当天已不在成分内（旧读面
// 的调用方按「当前成分」消费，含上界会把当日调出的票算回来）。
// `out_date` 列 NULL（仍在指数内）读出即 `OutDate == nil`，**不**折成零时刻
// （contracts v0.17.0，AD-11：零时刻会被读成「已于公元 1 年调出」）。
func (s *Store) IndexConstituents(ctx context.Context, indexCode string, asOf time.Time) ([]market.IndexConstituent, error) {
	sql := `SELECT id, index_code, symbol, in_date, out_date, COALESCE(weight, 0)
		FROM ` + s.table("index_constituents") + `
		WHERE index_code = $1
			AND (in_date IS NULL OR in_date <= $2)
			AND (out_date IS NULL OR out_date > $2)
		ORDER BY symbol`

	day := utcDate(asOf)
	out := make([]market.IndexConstituent, 0, 64)
	err := s.scanAll(ctx, sql, []any{indexCode, day}, func(rows Rows) error {
		var (
			c       market.IndexConstituent
			inDate  *time.Time
			outDate *time.Time
		)
		if err := rows.Scan(&c.ID, &c.IndexCode, &c.Symbol, &inDate, &outDate, &c.Weight); err != nil {
			return err
		}
		c.InDate = deref(inDate)
		c.OutDate = outDate
		out = append(out, c)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("store: read index constituents %s: %w", indexCode, err)
	}
	return out, nil
}

// IndexConstituentHistory 实现 `serving.LegacyReader`：该指数的全部区间行。
//
// 按 `(in_date, symbol)` 排序而不是 `symbol`：调用方要按回测区间筛，按进入
// 时间排能让「同一只票多次进出」的区间顺序稳定，也便于对拍。
func (s *Store) IndexConstituentHistory(ctx context.Context, indexCode string) ([]market.IndexConstituent, error) {
	sql := `SELECT id, index_code, symbol, in_date, out_date, COALESCE(weight, 0)
		FROM ` + s.table("index_constituents") + `
		WHERE index_code = $1
		ORDER BY in_date, symbol, out_date`

	out := make([]market.IndexConstituent, 0, 320)
	err := s.scanAll(ctx, sql, []any{indexCode}, func(rows Rows) error {
		var (
			c       market.IndexConstituent
			inDate  *time.Time
			outDate *time.Time
		)
		if err := rows.Scan(&c.ID, &c.IndexCode, &c.Symbol, &inDate, &outDate, &c.Weight); err != nil {
			return err
		}
		c.InDate = deref(inDate)
		c.OutDate = outDate
		out = append(out, c)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("store: read index constituent history %s: %w", indexCode, err)
	}
	return out, nil
}

// IndexConstituentCoverage 实现 `serving.LegacyReader`：区间数据起点 + 是否已派生历史。
//
// `ok` 的判据是有没有 `out_date` 非空的行——只有单期快照时所有行都开着，
// 此时按历史 as_of 读到的不一定是真实成分，不能报 PIT 可用。
func (s *Store) IndexConstituentCoverage(ctx context.Context, indexCode string) (time.Time, bool, error) {
	sql := `SELECT min(in_date), bool_or(out_date IS NOT NULL)
		FROM ` + s.table("index_constituents") + `
		WHERE index_code = $1`

	var (
		earliest   *time.Time
		hasHistory *bool
	)
	err := s.scanAll(ctx, sql, []any{indexCode}, func(rows Rows) error {
		return rows.Scan(&earliest, &hasHistory)
	})
	if err != nil {
		return time.Time{}, false, fmt.Errorf("store: read index constituent coverage %s: %w", indexCode, err)
	}
	if earliest == nil || hasHistory == nil || !*hasHistory {
		return time.Time{}, false, nil
	}
	return *earliest, true, nil
}
