package store_test

// PG 腿：只在 DATABASE_URL 存在时跑（CI 不设 ⇒ skip）。复用 write_pg_test.go
// 的临时 schema 隔离，验证 `ReferenceWriter` 的 ON CONFLICT 语义真的能跑：
//   - 同 symbol 二次 upsert 覆盖可变列（name/status）；
//   - 源端没给的字段（industry 空 / market_cap 0）不擦掉已有值；
//   - 日历按 trade_date 覆盖 is_trading_day。
//
// 为什么需要这条：单测只钉了参数形状，SQL 本身（别名、COALESCE、ON CONFLICT
// 列是否存在）只有真库能证明。

import (
	"context"
	"testing"
	"time"

	"github.com/ruoxizhnya/tellurion-contracts/domain/market"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion-data/internal/store"
)

func TestReferenceWriter_PG_UpsertStocksOverwritesAndPreservesUnknowns(t *testing.T) {
	pool := pgPool(t)
	scratch := scratchSchema(t, pool)
	writer, err := store.NewReferenceWriter(store.PoolWriteDB(pool), store.Options{MarketSchema: scratch})
	require.NoError(t, err)
	ctx := context.Background()

	listDate := time.Date(1991, 4, 3, 0, 0, 0, 0, time.UTC)
	delistDate := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	written, err := writer.UpsertStocks(ctx, []market.Stock{{
		Symbol: "000001.SZ", Name: "平安银行", Exchange: "SZSE",
		Industry: "银行", ListDate: listDate, DelistDate: &delistDate, Status: "active",
	}})
	require.NoError(t, err)
	assert.Equal(t, 1, written)

	// 第二轮：名称与状态变、源端没给 industry / market_cap / delist_date。
	written, err = writer.UpsertStocks(ctx, []market.Stock{{
		Symbol: "000001.SZ", Name: "平安银行(新)", Exchange: "SZSE", Status: "delisted",
	}})
	require.NoError(t, err)
	assert.Equal(t, 1, written)

	var name, industry, status string
	var marketCap *float64
	var storedDelist *time.Time
	err = pool.QueryRow(ctx,
		"SELECT name, industry, status, market_cap, delist_date FROM "+scratch+".stocks WHERE symbol = $1",
		"000001.SZ").Scan(&name, &industry, &status, &marketCap, &storedDelist)
	require.NoError(t, err)
	assert.Equal(t, "平安银行(新)", name, "name must be overwritten")
	assert.Equal(t, "银行", industry, "missing industry must not erase the stored value")
	assert.Equal(t, "delisted", status, "status must be overwritten")
	assert.Nil(t, marketCap, "market_cap 0 must stay NULL")
	require.NotNil(t, storedDelist, "delist_date must be persisted")
	assert.Equal(t, "2020-01-01", storedDelist.Format("2006-01-02"),
		"missing delist_date must not erase the stored value")
}

func TestReferenceWriter_PG_UpsertTradingDaysOverwritesOpenFlag(t *testing.T) {
	pool := pgPool(t)
	scratch := scratchSchema(t, pool)
	writer, err := store.NewReferenceWriter(store.PoolWriteDB(pool), store.Options{MarketSchema: scratch})
	require.NoError(t, err)
	ctx := context.Background()

	day := time.Date(2026, 11, 9, 0, 0, 0, 0, time.UTC)
	_, err = writer.UpsertTradingDays(ctx, []store.TradingDay{{Date: day, Exchange: "SSE", IsTradingDay: false}})
	require.NoError(t, err)
	_, err = writer.UpsertTradingDays(ctx, []store.TradingDay{{Date: day, Exchange: "SSE", IsTradingDay: true}})
	require.NoError(t, err)

	var open bool
	var exchange string
	err = pool.QueryRow(ctx,
		"SELECT exchange, is_trading_day FROM "+scratch+".trading_calendar WHERE trade_date = $1",
		day).Scan(&exchange, &open)
	require.NoError(t, err)
	assert.Equal(t, "SSE", exchange)
	assert.True(t, open, "second upsert must overwrite is_trading_day")

	var count int
	require.NoError(t, pool.QueryRow(ctx,
		"SELECT count(*) FROM "+scratch+".trading_calendar WHERE trade_date = $1", day).Scan(&count))
	assert.Equal(t, 1, count, "upsert must not duplicate the row")
}

// 历史区间整段替换的真库腿：区间行（含 out_date）真的落库、重跑幂等、
// 且只清这一个指数（另一个指数的行不受影响）。
func TestReferenceWriter_PG_ReplaceIndexConstituentHistoryIsIdempotentPerIndex(t *testing.T) {
	pool := pgPool(t)
	scratch := scratchSchema(t, pool)
	writer, err := store.NewReferenceWriter(store.PoolWriteDB(pool), store.Options{MarketSchema: scratch})
	require.NoError(t, err)
	ctx := context.Background()

	_, err = pool.Exec(ctx, "INSERT INTO "+scratch+
		`.index_constituents (index_code, symbol, in_date, out_date, weight)
		 VALUES ('000905.SH', '600000.SH', '2020-01-01', NULL, 1.0)`)
	require.NoError(t, err)

	start := time.Date(2021, 1, 29, 0, 0, 0, 0, time.UTC)
	end := time.Date(2021, 7, 30, 0, 0, 0, 0, time.UTC)
	rows := []market.IndexConstituent{
		{IndexCode: "000300.SH", Symbol: "600519.SH", InDate: start, Weight: 3.1},
		{IndexCode: "000300.SH", Symbol: "000001.SZ", InDate: start, OutDate: end, Weight: 1.0},
		{IndexCode: "000300.SH", Symbol: "600000.SH", InDate: end, Weight: 2.0},
	}
	written, err := writer.ReplaceIndexConstituentHistory(ctx, "000300.SH", rows)
	require.NoError(t, err)
	assert.Equal(t, 3, written)

	// 重跑同参数：行集不翻倍（幂等）。
	written, err = writer.ReplaceIndexConstituentHistory(ctx, "000300.SH", rows)
	require.NoError(t, err)
	assert.Equal(t, 3, written)

	var total int
	require.NoError(t, pool.QueryRow(ctx,
		"SELECT count(*) FROM "+scratch+".index_constituents WHERE index_code = '000300.SH'").Scan(&total))
	assert.Equal(t, 3, total, "rerun must replace, not append")

	// 期末时点：600519.SH（开放）+ 600000.SH（7-30 进入）；000001.SZ 已在 7-30 调出。
	var atEnd int
	require.NoError(t, pool.QueryRow(ctx,
		"SELECT count(*) FROM "+scratch+`.index_constituents
		 WHERE index_code = '000300.SH' AND in_date <= '2021-07-30'
		   AND (out_date IS NULL OR out_date > '2021-07-30')`).Scan(&atEnd))
	assert.Equal(t, 2, atEnd)

	// 另一个指数不受整段替换影响。
	var other int
	require.NoError(t, pool.QueryRow(ctx,
		"SELECT count(*) FROM "+scratch+".index_constituents WHERE index_code = '000905.SH'").Scan(&other))
	assert.Equal(t, 1, other)
}

// 增量推进的真库腿：新增插入、调出补 out_date、存量更新权重；同期重放幂等。
func TestReferenceWriter_PG_AdvanceIndexConstituentsDerivesIntervals(t *testing.T) {
	pool := pgPool(t)
	scratch := scratchSchema(t, pool)
	writer, err := store.NewReferenceWriter(store.PoolWriteDB(pool), store.Options{MarketSchema: scratch})
	require.NoError(t, err)
	ctx := context.Background()

	snap1 := time.Date(2026, 9, 30, 0, 0, 0, 0, time.UTC)
	snap2 := time.Date(2026, 10, 31, 0, 0, 0, 0, time.UTC)
	_, err = writer.AdvanceIndexConstituents(ctx, "000300.SH", snap1, []market.IndexConstituent{
		{IndexCode: "000300.SH", Symbol: "600519.SH", InDate: snap1, Weight: 3.1},
		{IndexCode: "000300.SH", Symbol: "000001.SZ", InDate: snap1, Weight: 1.0},
	})
	require.NoError(t, err)

	// 第二期：000001.SZ 调出，600519.SH 权重变，600000.SH 新进。
	_, err = writer.AdvanceIndexConstituents(ctx, "000300.SH", snap2, []market.IndexConstituent{
		{IndexCode: "000300.SH", Symbol: "600519.SH", InDate: snap2, Weight: 3.2},
		{IndexCode: "000300.SH", Symbol: "600000.SH", InDate: snap2, Weight: 2.0},
	})
	require.NoError(t, err)

	var openCount int
	require.NoError(t, pool.QueryRow(ctx,
		"SELECT count(*) FROM "+scratch+
			".index_constituents WHERE index_code = '000300.SH' AND out_date IS NULL").Scan(&openCount))
	assert.Equal(t, 2, openCount, "second snapshot leaves exactly two open rows")

	var outDate time.Time
	require.NoError(t, pool.QueryRow(ctx,
		"SELECT out_date FROM "+scratch+
			".index_constituents WHERE index_code = '000300.SH' AND symbol = '000001.SZ'").Scan(&outDate))
	assert.Equal(t, "2026-10-31", outDate.Format("2006-01-02"), "removed symbol must be closed at the next snapshot")

	var weight float64
	require.NoError(t, pool.QueryRow(ctx,
		"SELECT weight FROM "+scratch+
			".index_constituents WHERE index_code = '000300.SH' AND symbol = '600519.SH' AND out_date IS NULL").
		Scan(&weight))
	assert.InDelta(t, 3.2, weight, 1e-9, "surviving symbol keeps one open row with latest weight")

	// 同期重放：不新增行。
	_, err = writer.AdvanceIndexConstituents(ctx, "000300.SH", snap2, []market.IndexConstituent{
		{IndexCode: "000300.SH", Symbol: "600519.SH", InDate: snap2, Weight: 3.2},
		{IndexCode: "000300.SH", Symbol: "600000.SH", InDate: snap2, Weight: 2.0},
	})
	require.NoError(t, err)

	var total int
	require.NoError(t, pool.QueryRow(ctx,
		"SELECT count(*) FROM "+scratch+".index_constituents WHERE index_code = '000300.SH'").Scan(&total))
	assert.Equal(t, 3, total, "replaying the same snapshot must not append rows")
}

// 财报的真库腿：`ann_date` 落库、生成列 `available_date` 按它取值；
// 同参数重跑内容哈希不变（幂等 upsert）；NULL 不擦掉已有值。
func TestReferenceWriter_PG_UpsertFundamentalsKeepsAnnDateAndIsIdempotent(t *testing.T) {
	pool := pgPool(t)
	scratch := scratchSchema(t, pool)
	writer, err := store.NewReferenceWriter(store.PoolWriteDB(pool), store.Options{MarketSchema: scratch})
	require.NoError(t, err)
	ctx := context.Background()

	period := time.Date(2024, 9, 30, 0, 0, 0, 0, time.UTC)
	ann := time.Date(2024, 10, 25, 0, 0, 0, 0, time.UTC)
	roe := 12.5
	row := market.Fundamental{Symbol: "600036.SH", Date: period, AnnDate: &ann, ROE: &roe}

	written, err := writer.UpsertFundamentals(ctx, []market.Fundamental{row})
	require.NoError(t, err)
	assert.Equal(t, 1, written)

	rowHash := func() string {
		var h string
		require.NoError(t, pool.QueryRow(ctx,
			"SELECT md5(row_to_json(f)::text) FROM "+scratch+".stock_fundamentals f").Scan(&h))
		return h
	}
	first := rowHash()

	// 同参数重跑：行数不增加、内容逐字节不变。
	written, err = writer.UpsertFundamentals(ctx, []market.Fundamental{row})
	require.NoError(t, err)
	assert.Equal(t, 1, written)
	assert.Equal(t, first, rowHash(), "same-parameter rerun must be byte-identical (idempotent upsert)")

	var (
		storedAnn  *time.Time
		available  time.Time
		storedPE   *float64
		storedROE  *float64
		storedDate time.Time
	)
	require.NoError(t, pool.QueryRow(ctx,
		"SELECT trade_date, ann_date, available_date, pe, roe FROM "+scratch+
			".stock_fundamentals WHERE ts_code = '600036.SH'").Scan(
		&storedDate, &storedAnn, &available, &storedPE, &storedROE))
	assert.Equal(t, "2024-09-30", storedDate.Format("2006-01-02"))
	require.NotNil(t, storedAnn, "ann_date must be persisted")
	assert.Equal(t, "2024-10-25", storedAnn.Format("2006-01-02"))
	assert.Equal(t, "2024-10-25", available.Format("2006-01-02"),
		"available_date must follow ann_date (PIT), not the report period")
	assert.Nil(t, storedPE, "missing pe must stay NULL (nil≠0)")
	require.NotNil(t, storedROE)
	assert.InDelta(t, 12.5, *storedROE, 1e-9)

	// 第二轮：只给 roe 新值，NULL 列不许把已有的 ann_date 擦掉。
	newROE := 13.0
	_, err = writer.UpsertFundamentals(ctx, []market.Fundamental{{
		Symbol: "600036.SH", Date: period, ROE: &newROE,
	}})
	require.NoError(t, err)
	require.NoError(t, pool.QueryRow(ctx,
		"SELECT ann_date, roe FROM "+scratch+
			".stock_fundamentals WHERE ts_code = '600036.SH'").Scan(&storedAnn, &storedROE))
	require.NotNil(t, storedAnn, "NULL ann_date must not erase the stored value")
	assert.Equal(t, "2024-10-25", storedAnn.Format("2006-01-02"))
	require.NotNil(t, storedROE)
	assert.InDelta(t, 13.0, *storedROE, 1e-9)

	// 没有 ann_date 的期：available_date 退化成报告期（生成列的兜底语义）。
	_, err = writer.UpsertFundamentals(ctx, []market.Fundamental{{
		Symbol: "600036.SH", Date: time.Date(2024, 6, 30, 0, 0, 0, 0, time.UTC),
	}})
	require.NoError(t, err)
	require.NoError(t, pool.QueryRow(ctx,
		"SELECT available_date FROM "+scratch+
			".stock_fundamentals WHERE ts_code = '600036.SH' AND trade_date = '2024-06-30'").Scan(&available))
	assert.Equal(t, "2024-06-30", available.Format("2006-01-02"))
}

// 行情面估值的真库腿：`(ts_code, trade_date)` 复合主键去重、缺失列落 NULL
// （nil≠0）、同参数重跑逐字节不变、后到者只覆盖非 NULL 列。
func TestReferenceWriter_PG_UpsertDailyBasicIsIdempotentAndKeepsNulls(t *testing.T) {
	pool := pgPool(t)
	scratch := scratchSchema(t, pool)
	writer, err := store.NewReferenceWriter(store.PoolWriteDB(pool), store.Options{MarketSchema: scratch})
	require.NoError(t, err)
	ctx := context.Background()

	day := time.Date(2024, 3, 1, 0, 0, 0, 0, time.UTC)
	pe, peTTM, pb, totalMV := 10.1, 12.5, 0.9, 1.1e8
	row := store.DailyBasic{
		Symbol: "600036.SH", Date: day,
		PE: &pe, PETTM: &peTTM, PB: &pb, TotalMV: &totalMV,
	}

	written, err := writer.UpsertDailyBasic(ctx, []store.DailyBasic{row})
	require.NoError(t, err)
	assert.Equal(t, 1, written)

	rowHash := func() string {
		var h string
		require.NoError(t, pool.QueryRow(ctx,
			"SELECT md5(row_to_json(d)::text) FROM "+scratch+".daily_basic d").Scan(&h))
		return h
	}
	first := rowHash()

	var (
		gotPE, gotPETTM, gotPB, gotTotalMV *float64
		gotPS, gotDV, gotCirc              *float64
	)
	require.NoError(t, pool.QueryRow(ctx,
		"SELECT pe, pe_ttm, pb, ps, dv_ratio, total_mv, circ_mv FROM "+scratch+
			".daily_basic WHERE ts_code = '600036.SH' AND trade_date = $1", day).
		Scan(&gotPE, &gotPETTM, &gotPB, &gotPS, &gotDV, &gotTotalMV, &gotCirc))
	require.NotNil(t, gotPE)
	require.NotNil(t, gotPETTM)
	require.NotNil(t, gotPB)
	require.NotNil(t, gotTotalMV)
	assert.InDelta(t, 10.1, *gotPE, 1e-9)
	assert.InDelta(t, 12.5, *gotPETTM, 1e-9, "pe_ttm must land in its own column, not pe")
	assert.InDelta(t, 0.9, *gotPB, 1e-9)
	assert.InDelta(t, 1.1e8, *gotTotalMV, 1e-9)
	assert.Nil(t, gotPS, "missing ps must stay NULL (nil≠0)")
	assert.Nil(t, gotDV, "missing dv_ratio must stay NULL (nil≠0)")
	assert.Nil(t, gotCirc, "missing circ_mv must stay NULL (nil≠0)")

	// 同参数重跑：行数不增加、内容逐字节不变。
	written, err = writer.UpsertDailyBasic(ctx, []store.DailyBasic{row})
	require.NoError(t, err)
	assert.Equal(t, 1, written)
	assert.Equal(t, first, rowHash(), "same-parameter rerun must be byte-identical (idempotent upsert)")

	var count int
	require.NoError(t, pool.QueryRow(ctx,
		"SELECT count(*) FROM "+scratch+".daily_basic").Scan(&count))
	assert.Equal(t, 1, count, "composite key must dedupe, not append")

	// 第二轮：只给 pe 新值，NULL 列不许把已写入的 pe_ttm 擦掉。
	newPE := 11.2
	_, err = writer.UpsertDailyBasic(ctx, []store.DailyBasic{{
		Symbol: "600036.SH", Date: day, PE: &newPE,
	}})
	require.NoError(t, err)
	require.NoError(t, pool.QueryRow(ctx,
		"SELECT pe, pe_ttm FROM "+scratch+
			".daily_basic WHERE ts_code = '600036.SH' AND trade_date = $1", day).
		Scan(&pe, &peTTM))
	assert.InDelta(t, 11.2, pe, 1e-9, "non-NULL pe must overwrite")
	assert.InDelta(t, 12.5, peTTM, 1e-9, "NULL pe_ttm must not erase the stored value")

	// 空 ts_code / 零交易日拒写（交易日是主键的一半）。
	_, err = writer.UpsertDailyBasic(ctx, []store.DailyBasic{{Symbol: "600036.SH"}})
	require.Error(t, err)
}
