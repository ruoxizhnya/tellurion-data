package store

// 参考数据（reference data）写面：`stocks` 与 `trading_calendar`。
//
// 为什么不是 `BulkInsert`：这两张表是 C 集（无 `visible_at`、无 data_type
// 声明），它们不是观测流而是「参照系」——点位闸门（visible_at 整批门）对它
// 不成立。幂等语义也不同：
//   - 点位：同内容 no-op、异内容整批回滚（历史值不可改）；
//   - 参考数据：后到者覆盖可变列（名称/行业/状态会变，旧值没有保留价值）。
//
// 归属与门禁见 `docs/db-schema.md` §9；本文件只负责「把一行 upsert 进去」。

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/ruoxizhnya/tellurion-contracts/domain/market"

	"tellurion-data/internal/ingest"
)

// ErrMixedTradingExchanges 表示一批交易日历混入了多个交易所。
//
// `market.trading_calendar` 是**单一 A 股交易日历**（主键只有 `trade_date`，
// 没有交易所维度）：同一天 SSE/SZSE/BSE 的开闭市一致，`exchange` 列只是
// 「最近一次写入来源」的 provenance，不是 key。一批里混多个交易所说明调用方
// 在按交易所分片写，后到者会覆盖前者——这是本表语义不允许的用法，拒写。
var ErrMixedTradingExchanges = errors.New("store: trading calendar batch mixes exchanges")

// ErrInvalidIndexWeight 表示成分权重不合法（非正或非有限）。
//
// ADR-0015：写面拒绝替调用方做决定——`0 → NULL` 的静默折叠会抹掉「源端给了 0」
// 这个事实，`NaN → NULL` 会把「源端给了脏值」洗成「未披露」。未知请传 `nil`；
// 权重是百分比，非正与 NaN/±Inf 都没有观测语义（库侧由
// `ck_index_constituents_weight` 再兜一层，见 `internal/schema/market.go`）。
var ErrInvalidIndexWeight = errors.New("store: index weight must be a finite positive number or nil")

// TradingDay 是 `market.trading_calendar` 的行（store 侧镜像）。
//
// 与 `ingest.TradingDay` 字段同形但**不是同一个类型**：store 不 import
// ingest（存储不认识采集语义），投影在 `internal/sync` 的参考数据执行器里做。
type TradingDay struct {
	Date         time.Time
	Exchange     string
	IsTradingDay bool
}

// ReferenceWriter 是参考数据的 PG 写面。
type ReferenceWriter struct {
	db     WriteDB
	prefix string
}

// NewReferenceWriter 构造参考数据写面。prefix 口径与 `New` / `NewWriter` 一致
// （空串 = public）。
func NewReferenceWriter(db WriteDB, opts Options) (*ReferenceWriter, error) {
	if db == nil {
		return nil, fmt.Errorf("store: nil reference write db")
	}
	prefix := opts.MarketSchema
	if prefix == "" {
		prefix = "public"
	}
	return &ReferenceWriter{db: db, prefix: prefix}, nil
}

// UpsertStocks 按 `symbol` 覆盖可变列，返回写入行数（pgx 的 RowsAffected 之和）。
//
// 空值语义（contracts v0.17.0 / CONTRACTS-REQ-02）：`industry` 空串 → NULL
// （源端没给分类）；`market_cap` **nil → NULL，显式 0 原样写 0** —— 指针三态
// 让「拿不到市值」与「市值真的为 0」可分，`nullIfNilFloat` 不做任何折零
// （0 会污染加权计算，是 AD-7 的核心失效方式）；`list_date` /
// `delist_date` 零值/未给 → NULL。冲突时用 `COALESCE(EXCLUDED.col, 表.col)`
// 保住已有值——源端某次没给的字段不该把上一轮已经写好的值擦掉。
//
// `delist_date` 必须落库（ADR-0009 决策二）：回测的历史票池要按退市日截断，
// 只靠 `status='delisted'` 无法回答「某日是否已退市」，会引入幸存者偏差。
func (w *ReferenceWriter) UpsertStocks(ctx context.Context, stocks []market.Stock) (int, error) {
	if len(stocks) == 0 {
		return 0, nil
	}

	tx, err := w.db.BeginTx(ctx)
	if err != nil {
		return 0, err
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback(ctx)
		}
	}()

	const stmt = `INSERT INTO %s AS s
		(symbol, name, exchange, industry, market_cap, list_date, delist_date, status, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, NOW(), NOW())
		ON CONFLICT (symbol) DO UPDATE SET
			name        = EXCLUDED.name,
			exchange    = EXCLUDED.exchange,
			industry    = COALESCE(EXCLUDED.industry, s.industry),
			market_cap  = COALESCE(EXCLUDED.market_cap, s.market_cap),
			list_date   = COALESCE(EXCLUDED.list_date, s.list_date),
			delist_date = COALESCE(EXCLUDED.delist_date, s.delist_date),
			status      = EXCLUDED.status,
			updated_at  = NOW()`
	sql := fmt.Sprintf(stmt, w.table("stocks"))

	written := 0
	for _, stock := range stocks {
		status := stock.Status
		if status == "" {
			status = "active"
		}
		tag, err := tx.Exec(ctx, sql,
			stock.Symbol,
			stock.Name,
			stock.Exchange,
			nullIfEmpty(stock.Industry),
			nullIfNilFloat(stock.MarketCap),
			nullIfZeroTime(stock.ListDate),
			nullIfNilTime(stock.DelistDate),
			status,
		)
		if err != nil {
			return 0, fmt.Errorf("store: upsert stock %s: %w", stock.Symbol, err)
		}
		written += int(tag.RowsAffected())
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	committed = true
	return written, nil
}

// UpsertTradingDays 按 `trade_date` 覆盖 `exchange` / `is_trading_day`。
//
// 单交易所假设（ADR-0009）：主键只有 `trade_date`，表是**一张** A 股交易日历；
// `exchange` 只记录来源，不是维度。因此一批里出现多个交易所就拒写——否则
// 后到者会静默覆盖前者，而读方（`GET /api/v1/trading/calendar`）根本不区分
// 交易所。真要做分交易所日历时，先把主键改成 `(exchange, trade_date)` 并改
// 读方，属另立单（ADR-0009 的重开条件）。
func (w *ReferenceWriter) UpsertTradingDays(ctx context.Context, days []TradingDay) (int, error) {
	if len(days) == 0 {
		return 0, nil
	}

	exchanges := make([]string, len(days))
	first := ""
	for i, day := range days {
		exchanges[i] = normalizeExchange(day.Exchange)
		if first == "" {
			first = exchanges[i]
			continue
		}
		if exchanges[i] != first {
			return 0, fmt.Errorf("%w: first=%s, got=%s", ErrMixedTradingExchanges, first, exchanges[i])
		}
	}

	tx, err := w.db.BeginTx(ctx)
	if err != nil {
		return 0, err
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback(ctx)
		}
	}()

	const stmt = `INSERT INTO %s AS c (trade_date, exchange, is_trading_day)
		VALUES ($1, $2, $3)
		ON CONFLICT (trade_date) DO UPDATE SET
			exchange       = EXCLUDED.exchange,
			is_trading_day = EXCLUDED.is_trading_day`
	sql := fmt.Sprintf(stmt, w.table("trading_calendar"))

	written := 0
	for i, day := range days {
		tag, err := tx.Exec(ctx, sql, utcDate(day.Date), exchanges[i], day.IsTradingDay)
		if err != nil {
			return 0, fmt.Errorf("store: upsert trading day %s: %w", day.Date.Format("2006-01-02"), err)
		}
		written += int(tag.RowsAffected())
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	committed = true
	return written, nil
}

// ReplaceIndexConstituentHistory 以「整指数整段历史」语义替换该指数的全部成分区间行。
//
// 用于 `index_constituents_history` 回填作业：一次作业产出的是一组
// `[in_date, out_date)` 区间（由相邻月末快照差分得到），同一事务内先删该指数
// 的全部行、再整批插入。这样重跑幂等（不会累积重复区间），也不会留下上一轮
// 已不存在于新区间集里的旧行。
//
// 只删**这一个指数**的行：跨指数互不影响。空 `index_code` / `symbol` / 零
// `in_date` 拒写；`out_date` 非 nil 时必须晚于 `in_date`（半开区间，同日进出
// 没有意义）。`OutDate == nil` = 仍在指数内（contracts v0.17.0，AD-11），写 SQL
// NULL，不再用零时刻冒充——零时刻落库会被读面读成「已于公元 1 年调出」。
//
// **权重三态（ADR-0015）**：`Weight == nil` = 源端本期未披露 ⇒ 写 SQL NULL；
// 非正值或非有限值 = **拒收**（`ErrInvalidIndexWeight`，报文带行号/符号与值）。
// 这里刻意不做任何静默折叠：折叠会把「源端给了 0 / 给了 NaN」这些事实抹掉，
// 而这正是本轮在杀的形状。库侧还有 `ck_index_constituents_weight`，所以
// 「本列只可能是正有限值或 NULL」不依赖调用方自觉。0 权重若真有合法观测语义，
// 须先重开 ADR-0015（契约类型 + 读面 + 本写面三处一起改），不能靠写面替它做决定。
func (w *ReferenceWriter) ReplaceIndexConstituentHistory(ctx context.Context, indexCode string, rows []ingest.ConstituentInterval) (int, error) {
	indexCode = strings.TrimSpace(indexCode)
	if indexCode == "" {
		return 0, fmt.Errorf("store: index constituent history requires index_code")
	}
	if len(rows) == 0 {
		return 0, fmt.Errorf("store: index constituent history for %s has no rows", indexCode)
	}
	for i, row := range rows {
		if strings.TrimSpace(row.IndexCode) != indexCode {
			return 0, fmt.Errorf("store: index constituent history row %d has index_code %q, want %q", i, row.IndexCode, indexCode)
		}
		if strings.TrimSpace(row.Symbol) == "" || row.InDate.IsZero() {
			return 0, fmt.Errorf("store: index constituent history row %d has empty symbol or zero in_date", i)
		}
		if row.OutDate != nil && !row.OutDate.After(row.InDate) {
			return 0, fmt.Errorf("store: index constituent history row %d out_date %s must be after in_date %s",
				i, row.OutDate.Format("2006-01-02"), row.InDate.Format("2006-01-02"))
		}
		if err := checkIndexWeight(row.Symbol, row.Weight); err != nil {
			return 0, fmt.Errorf("store: index constituent history row %d: %w", i, err)
		}
	}

	tx, err := w.db.BeginTx(ctx)
	if err != nil {
		return 0, err
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback(ctx)
		}
	}()

	deleteSQL := fmt.Sprintf(`DELETE FROM %s WHERE index_code = $1`, w.table("index_constituents"))
	if _, err := tx.Exec(ctx, deleteSQL, indexCode); err != nil {
		return 0, fmt.Errorf("store: clear index constituent history %s: %w", indexCode, err)
	}

	insertSQL := fmt.Sprintf(`INSERT INTO %s (index_code, symbol, in_date, out_date, weight)
		VALUES ($1, $2, $3, $4, $5)`, w.table("index_constituents"))
	written := 0
	for _, row := range rows {
		if _, err := tx.Exec(ctx, insertSQL,
			row.IndexCode,
			row.Symbol,
			utcDate(row.InDate),
			nullIfNilTime(row.OutDate),
			nullIfNilFloat(row.Weight),
		); err != nil {
			return 0, fmt.Errorf("store: insert index constituent history %s/%s: %w", row.IndexCode, row.Symbol, err)
		}
		written++
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	committed = true
	return written, nil
}

// AdvanceIndexConstituents 把一期月末快照**增量推进**到现有区间集上。
//
// 为什么不再「整期替换当前行」：当前行现在是历史区间的一部分，整期替换会把
// 回填好的 `in_date/out_date` 冲成单期快照。增量语义（同一事务）：
//   - 本期缺席的在册行 → `out_date = snapshot`（首次观测到缺席的期日）；
//   - 本期新出现的票 → 插入 `in_date = snapshot`、`out_date NULL`；
//   - 两期都在的票 → 只把 `weight` 更新成本期值（`NULL` 不擦旧值）。
//
// 幂等：同一期快照重放时没有可关闭/可插入的行，权重写成同值；不产生新行。
// 空 `index_code` / 零 `snapshot` / 空 `symbol` 拒写——快照日是区间的边界，
// 静默当「今天」会让历史区间整体偏移。
//
// 权重三态同 `ReplaceIndexConstituentHistory`（ADR-0015）：`nil` = 本期未披露
// ⇒ `COALESCE($3, weight)` 保留旧值；非正值 / 非有限值拒收，不做静默折叠。
func (w *ReferenceWriter) AdvanceIndexConstituents(ctx context.Context, indexCode string, snapshot time.Time, rows []ingest.IndexWeightRow) (int, error) {
	indexCode = strings.TrimSpace(indexCode)
	if indexCode == "" {
		return 0, fmt.Errorf("store: advance index constituents requires index_code")
	}
	if snapshot.IsZero() {
		return 0, fmt.Errorf("store: advance index constituents for %s requires a snapshot date", indexCode)
	}
	if len(rows) == 0 {
		return 0, fmt.Errorf("store: advance index constituents for %s has no rows", indexCode)
	}
	symbols := make([]string, 0, len(rows))
	for i, row := range rows {
		if strings.TrimSpace(row.Symbol) == "" {
			return 0, fmt.Errorf("store: advance index constituents row %d has empty symbol", i)
		}
		if err := checkIndexWeight(row.Symbol, row.Weight); err != nil {
			return 0, fmt.Errorf("store: advance index constituents row %d: %w", i, err)
		}
		symbols = append(symbols, row.Symbol)
	}

	tx, err := w.db.BeginTx(ctx)
	if err != nil {
		return 0, err
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback(ctx)
		}
	}()

	table := w.table("index_constituents")
	closeSQL := fmt.Sprintf(`UPDATE %s SET out_date = $2::date
		WHERE index_code = $1::text AND out_date IS NULL AND in_date <= $2::date AND symbol <> ALL($3::text[])`, table)
	tag, err := tx.Exec(ctx, closeSQL, indexCode, utcDate(snapshot), symbols)
	if err != nil {
		return 0, fmt.Errorf("store: close removed index constituents %s: %w", indexCode, err)
	}
	written := int(tag.RowsAffected())

	insertSQL := fmt.Sprintf(`INSERT INTO %s (index_code, symbol, in_date, out_date, weight)
		SELECT $1::text, $2::text, $3::date, NULL, $4::double precision
		WHERE NOT EXISTS (
			SELECT 1 FROM %s WHERE index_code = $1::text AND symbol = $2::text AND out_date IS NULL
		)`, table, table)
	updateSQL := fmt.Sprintf(`UPDATE %s SET weight = COALESCE($3::double precision, weight)
		WHERE index_code = $1::text AND symbol = $2::text AND out_date IS NULL`, table)
	for _, row := range rows {
		tag, err := tx.Exec(ctx, insertSQL,
			indexCode, row.Symbol, utcDate(snapshot), nullIfNilFloat(row.Weight))
		if err != nil {
			return 0, fmt.Errorf("store: insert new index constituent %s/%s: %w", indexCode, row.Symbol, err)
		}
		inserted := int(tag.RowsAffected())
		written += inserted
		if inserted > 0 {
			continue
		}
		tag, err = tx.Exec(ctx, updateSQL, indexCode, row.Symbol, nullIfNilFloat(row.Weight))
		if err != nil {
			return 0, fmt.Errorf("store: update index constituent weight %s/%s: %w", indexCode, row.Symbol, err)
		}
		written += int(tag.RowsAffected())
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	committed = true
	return written, nil
}

// UpsertFundamentals 按 `(ts_code, trade_date)` 覆盖财报可变列。
//
// 为什么走参考数据语义而不是 `BulkInsert`：`market.stock_fundamentals` 是
// C 集（可见性判据是生成列 `available_date = COALESCE(ann_date, trade_date)`，
// 没有 `visible_at`），而且财报会被**更正/追溯调整**——「同主键异内容整批
// 回滚」会让一份更正永远写不进去。这里的口径是「后到者覆盖可变列」：
// 新值非 NULL 才覆盖，NULL 保留旧值（源端某次没给不该擦掉上一轮写好的值）。
//
// `available_date` 是生成列，不出现在 INSERT 列表里。空 `ts_code` / 零报告期
// 拒写：报告期是主键的一半，静默丢行等于让作业「成功但少数据」。
func (w *ReferenceWriter) UpsertFundamentals(ctx context.Context, rows []market.Fundamental) (int, error) {
	if len(rows) == 0 {
		return 0, nil
	}
	for i, row := range rows {
		if strings.TrimSpace(row.Symbol) == "" || row.Date.IsZero() {
			return 0, fmt.Errorf("store: fundamentals row %d has empty ts_code or zero report date", i)
		}
	}

	tx, err := w.db.BeginTx(ctx)
	if err != nil {
		return 0, err
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback(ctx)
		}
	}()

	const stmt = `INSERT INTO %s AS f
		(ts_code, trade_date, ann_date, end_date, pe, pb, ps, roe, roa, debt_to_equity,
		 gross_margin, net_margin, revenue, net_profit, total_assets, total_liab)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16)
		ON CONFLICT (ts_code, trade_date) DO UPDATE SET
			ann_date       = COALESCE(EXCLUDED.ann_date, f.ann_date),
			end_date       = COALESCE(EXCLUDED.end_date, f.end_date),
			pe             = COALESCE(EXCLUDED.pe, f.pe),
			pb             = COALESCE(EXCLUDED.pb, f.pb),
			ps             = COALESCE(EXCLUDED.ps, f.ps),
			roe            = COALESCE(EXCLUDED.roe, f.roe),
			roa            = COALESCE(EXCLUDED.roa, f.roa),
			debt_to_equity = COALESCE(EXCLUDED.debt_to_equity, f.debt_to_equity),
			gross_margin   = COALESCE(EXCLUDED.gross_margin, f.gross_margin),
			net_margin     = COALESCE(EXCLUDED.net_margin, f.net_margin),
			revenue        = COALESCE(EXCLUDED.revenue, f.revenue),
			net_profit     = COALESCE(EXCLUDED.net_profit, f.net_profit),
			total_assets   = COALESCE(EXCLUDED.total_assets, f.total_assets),
			total_liab     = COALESCE(EXCLUDED.total_liab, f.total_liab)`
	sql := fmt.Sprintf(stmt, w.table("stock_fundamentals"))

	written := 0
	for _, row := range rows {
		tag, err := tx.Exec(ctx, sql,
			row.Symbol,
			utcDate(row.Date),
			nullIfNilTime(row.AnnDate),
			utcDate(row.Date),
			row.PE,
			row.PB,
			row.PS,
			row.ROE,
			row.ROA,
			row.DebtToEquity,
			row.GrossMargin,
			row.NetMargin,
			row.Revenue,
			row.NetProfit,
			row.TotalAssets,
			row.TotalLiab,
		)
		if err != nil {
			return 0, fmt.Errorf("store: upsert fundamentals %s/%s: %w",
				row.Symbol, row.Date.Format("2006-01-02"), err)
		}
		written += int(tag.RowsAffected())
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	committed = true
	return written, nil
}

// DailyBasic 是 `market.daily_basic` 的行（store 侧镜像，与 `ingest.DailyBasic` 同形）。
//
// 与 `market.Fundamental` 分开：这里是每个交易日一个截面值，PIT 判据是
// `trade_date`（收盘后可见），不是报告期/公告日。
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

// UpsertDailyBasic 按 `(ts_code, trade_date)` 覆盖估值列。
//
// 参考数据语义：后到者用非 NULL 覆盖，NULL 保留旧值（源端某次没给不该擦掉
// 上一轮写好的值）；不做内容比对整批回滚。空 `ts_code` / 零交易日拒写：
// 交易日是主键的一半，静默丢行等于让作业「成功但少数据」。
func (w *ReferenceWriter) UpsertDailyBasic(ctx context.Context, rows []DailyBasic) (int, error) {
	if len(rows) == 0 {
		return 0, nil
	}
	for i, row := range rows {
		if strings.TrimSpace(row.Symbol) == "" || row.Date.IsZero() {
			return 0, fmt.Errorf("store: daily basic row %d has empty ts_code or zero trade date", i)
		}
	}

	tx, err := w.db.BeginTx(ctx)
	if err != nil {
		return 0, err
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback(ctx)
		}
	}()

	const stmt = `INSERT INTO %s AS d
		(ts_code, trade_date, pe, pe_ttm, pb, ps, ps_ttm, dv_ratio, total_mv, circ_mv)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		ON CONFLICT (ts_code, trade_date) DO UPDATE SET
			pe       = COALESCE(EXCLUDED.pe, d.pe),
			pe_ttm   = COALESCE(EXCLUDED.pe_ttm, d.pe_ttm),
			pb       = COALESCE(EXCLUDED.pb, d.pb),
			ps       = COALESCE(EXCLUDED.ps, d.ps),
			ps_ttm   = COALESCE(EXCLUDED.ps_ttm, d.ps_ttm),
			dv_ratio = COALESCE(EXCLUDED.dv_ratio, d.dv_ratio),
			total_mv = COALESCE(EXCLUDED.total_mv, d.total_mv),
			circ_mv  = COALESCE(EXCLUDED.circ_mv, d.circ_mv)`
	sql := fmt.Sprintf(stmt, w.table("daily_basic"))

	written := 0
	for _, row := range rows {
		tag, err := tx.Exec(ctx, sql,
			row.Symbol,
			utcDate(row.Date),
			row.PE,
			row.PETTM,
			row.PB,
			row.PS,
			row.PSTTM,
			row.DVRatio,
			row.TotalMV,
			row.CircMV,
		)
		if err != nil {
			return 0, fmt.Errorf("store: upsert daily basic %s/%s: %w",
				row.Symbol, row.Date.Format("2006-01-02"), err)
		}
		written += int(tag.RowsAffected())
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	committed = true
	return written, nil
}

// normalizeExchange 把缺省/大小写差异折成 DDL CHECK 认可的取值。
func normalizeExchange(exchange string) string {
	exchange = strings.ToUpper(strings.TrimSpace(exchange))
	if exchange == "" {
		return "SSE"
	}
	return exchange
}

// table 返回带 schema 前缀的表名（与 `Store.table` 同口径）。
func (w *ReferenceWriter) table(name string) string { return w.prefix + "." + name }

// nullIfEmpty 把空串折成 NULL（「源端没给」不是「值为空」）。
func nullIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// checkIndexWeight 是成分权重的三态校验（ADR-0015）。
//
// `nil` = 源端本期未披露（合法，写 SQL NULL）；非正值（`0` / 负数）与**非有限值**
// （`NaN` / `±Inf`）= 本仓没有这种观测语义，拒收并说清是哪一行、是什么值，而不是
// 静默折成 NULL。库侧另有 `ck_index_constituents_weight`（`weight IS NULL OR
// (weight > 0 AND weight <> 'NaN' AND weight < 'Infinity')`）兜底，这里是同一条
// 不变式的第一道、也是会给人看的报文的那一道。
func checkIndexWeight(symbol string, weight *float64) error {
	if weight == nil {
		return nil
	}
	if math.IsNaN(*weight) || math.IsInf(*weight, 0) {
		return fmt.Errorf("%w: %s 权重为 %v（非有限值 = 源端脏数据，本仓不接受 NaN/±Inf）",
			ErrInvalidIndexWeight, strings.TrimSpace(symbol), *weight)
	}
	if *weight <= 0 {
		return fmt.Errorf("%w: %s 权重为 %v；源端未披露请传 nil，不要用 0（ADR-0015）",
			ErrInvalidIndexWeight, strings.TrimSpace(symbol), *weight)
	}
	return nil
}

// nullIfNilFloat 把 nil 折成 NULL、显式值（含 0）原样写入。
//
// 指针三态的唯一落地点（contracts v0.17.0 / CONTRACTS-REQ-02）：`nil` = 拿不到，
// `&0` = 真的是 0，两者必须写进不同的 SQL 值。
func nullIfNilFloat(f *float64) any {
	if f == nil {
		return nil
	}
	return *f
}

// nullIfZeroTime 把零值时间折成 NULL（`list_date` 缺失）。
func nullIfZeroTime(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return utcDate(t)
}

// nullIfNilTime 把 nil 指针折成 NULL（`delist_date` 缺失 = 仍在市；
// `out_date` 缺失 = 仍在指数内），非 nil 零时刻同样折 NULL（零时刻不是合法日期）。
func nullIfNilTime(t *time.Time) any {
	if t == nil || t.IsZero() {
		return nil
	}
	return utcDate(*t)
}
