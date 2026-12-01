package store_test

// PG 腿：只在 DATABASE_URL 存在时跑（CI 不设 ⇒ skip）。复用 write_pg_test.go
// 的临时 schema 隔离，验证 `ReferenceWriter` 的 ON CONFLICT 语义真的能跑：
//   - 同 symbol 二次 upsert 覆盖可变列（name/status）；
//   - 源端没给的字段（industry 空 / market_cap nil）不擦掉已有值；
//   - 日历按 trade_date 覆盖 is_trading_day。
//
// 为什么需要这条：单测只钉了参数形状，SQL 本身（别名、COALESCE、ON CONFLICT
// 列是否存在）只有真库能证明。

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/ruoxizhnya/tellurion-contracts/domain/market"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion-data/internal/ingest"
	"tellurion-data/internal/store"
)

// weightOf 造一个「源端明确披露」的权重（ADR-0015 三态：nil = 未披露）。
func weightOf(v float64) *float64 { return &v }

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
	assert.Nil(t, marketCap, "nil market_cap must stay SQL NULL（不得写成 0）")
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
	rows := []ingest.ConstituentInterval{
		{IndexCode: "000300.SH", Symbol: "600519.SH", InDate: start, Weight: weightOf(3.1)},
		{IndexCode: "000300.SH", Symbol: "000001.SZ", InDate: start, OutDate: &end, Weight: weightOf(1.0)},
		{IndexCode: "000300.SH", Symbol: "600000.SH", InDate: end, Weight: weightOf(2.0)},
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
	_, err = writer.AdvanceIndexConstituents(ctx, "000300.SH", snap1, []ingest.IndexWeightRow{
		{Symbol: "600519.SH", Weight: weightOf(3.1)},
		{Symbol: "000001.SZ", Weight: weightOf(1.0)},
	})
	require.NoError(t, err)

	// 第二期：000001.SZ 调出，600519.SH 权重变，600000.SH 新进。
	_, err = writer.AdvanceIndexConstituents(ctx, "000300.SH", snap2, []ingest.IndexWeightRow{
		{Symbol: "600519.SH", Weight: weightOf(3.2)},
		{Symbol: "600000.SH", Weight: weightOf(2.0)},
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
	_, err = writer.AdvanceIndexConstituents(ctx, "000300.SH", snap2, []ingest.IndexWeightRow{
		{Symbol: "600519.SH", Weight: weightOf(3.2)},
		{Symbol: "600000.SH", Weight: weightOf(2.0)},
	})
	require.NoError(t, err)

	var total int
	require.NoError(t, pool.QueryRow(ctx,
		"SELECT count(*) FROM "+scratch+".index_constituents WHERE index_code = '000300.SH'").Scan(&total))
	assert.Equal(t, 3, total, "replaying the same snapshot must not append rows")
}

// 库层的结构性事实（ADR-0015）：`weight` 只允许 NULL 或正有限值，不靠写面自觉。
//
// 判据是**绕过 Go 写面、直接 SQL 插非法值**必须被库拒（SQLSTATE 23514 =
// check_violation，且约束名可定位），而 `NULL`（源端未披露）与正值必须能写。
// 非法值包含 `NaN` / `±Inf`：Postgres 的 float8 排序把 NaN 当作大于一切非 NaN 值，
// 少了谓词里的 `<> 'NaN'` 它们会静默进库。把 `ck_index_constituents_weight`
// 从 DDL / 回填里删掉或弱化，本用例立刻红。
func TestReferenceWriter_PG_DatabaseRejectsInvalidWeight(t *testing.T) {
	pool := pgPool(t)
	scratch := scratchSchema(t, pool)
	ctx := context.Background()

	// 先确认约束在位，否则下面的「必须被拒」会退化成空断言。
	var conname string
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT conname FROM pg_constraint WHERE conrelid = to_regclass($1) AND conname = $2`,
		scratch+".index_constituents", "ck_index_constituents_weight").Scan(&conname))

	insert := "INSERT INTO " + scratch + ".index_constituents (index_code, symbol, in_date, weight) VALUES ($1, $2, $3, $4)"

	_, err := pool.Exec(ctx, insert, "000300.SH", "600519.SH", "2021-01-29", nil)
	require.NoError(t, err, "weight NULL 必须合法：源端未披露是一个事实")

	_, err = pool.Exec(ctx, insert, "000300.SH", "600000.SH", "2021-01-29", 3.1)
	require.NoError(t, err, "正权重必须合法")

	for _, bad := range []float64{0, -1.5, math.NaN(), math.Inf(1), math.Inf(-1)} {
		_, err := pool.Exec(ctx, insert, "000300.SH", "000001.SZ", "2021-01-29", bad)
		require.Error(t, err, "weight=%v 必须被库拒（读面不许替它兜底）", bad)
		var pgErr *pgconn.PgError
		require.ErrorAs(t, err, &pgErr)
		assert.Equal(t, "23514", pgErr.Code, "weight=%v 必须是 check_violation，不是连接/权限错误", bad)
		assert.Equal(t, "ck_index_constituents_weight", pgErr.ConstraintName, "约束名要能定位到 ADR-0015")
	}

	var rows int
	require.NoError(t, pool.QueryRow(ctx,
		"SELECT count(*) FROM "+scratch+".index_constituents").Scan(&rows))
	assert.Equal(t, 2, rows, "被拒的两行不许留下任何写入")
}

// 可缺失字段的真库往返（contracts v0.17.0 / AD-7、AD-11）：
//
//	写入 nil  ⇒ SQL NULL ⇒ 读回 nil（不是 0、不是零时刻）；
//	写入 &0   ⇒ SQL 0    ⇒ 读回 &0（真实 0 与「拿不到」必须可分）；
//	写入真实值 ⇒ 原值。
//
// 为什么必须真库：单测只钉了参数形状，`NULL` 与 `0` 是不是真的落成两个不同的
// 列值、`pgx` 扫描 NULL 到 `*float64` / `*time.Time` 是不是真的给 nil，只有
// Timescale 实例能证明。
func TestReferenceWriter_PG_ReferenceNullabilityRoundTrip(t *testing.T) {
	pool := pgPool(t)
	scratch := scratchSchema(t, pool)
	writer, err := store.NewReferenceWriter(store.PoolWriteDB(pool), store.Options{MarketSchema: scratch})
	require.NoError(t, err)
	reader, err := store.New(store.PoolQuerier(pool), store.Options{MarketSchema: scratch})
	require.NoError(t, err)
	ctx := context.Background()

	zeroCap := 0.0
	realCap := 1234567.89
	_, err = writer.UpsertStocks(ctx, []market.Stock{
		{Symbol: "000001.SZ", Name: "拿不到市值", Exchange: "SZSE", Status: "active"},
		{Symbol: "000002.SZ", Name: "零市值", Exchange: "SZSE", MarketCap: &zeroCap, Status: "active"},
		{Symbol: "600000.SH", Name: "有市值", Exchange: "SSE", MarketCap: &realCap, Status: "active"},
	})
	require.NoError(t, err)

	// 单只读面
	missing, found, err := reader.Stock(ctx, "000001.SZ")
	require.NoError(t, err)
	require.True(t, found)
	assert.Nil(t, missing.MarketCap, "写入 nil ⇒ 读回 nil（不得折成 0）")

	zero, found, err := reader.Stock(ctx, "000002.SZ")
	require.NoError(t, err)
	require.True(t, found)
	require.NotNil(t, zero.MarketCap, "显式 0 是一个真实观测，读回不能是 nil")
	assert.Equal(t, 0.0, *zero.MarketCap, "0 必须原样保留")

	real, found, err := reader.Stock(ctx, "600000.SH")
	require.NoError(t, err)
	require.True(t, found)
	require.NotNil(t, real.MarketCap)
	assert.InDelta(t, realCap, *real.MarketCap, 1e-9)

	// 列表读面同一口径（不许在 SELECT 里 COALESCE 成 0）
	all, err := reader.Stocks(ctx, "")
	require.NoError(t, err)
	bySymbol := make(map[string]market.Stock, len(all))
	for _, s := range all {
		bySymbol[s.Symbol] = s
	}
	assert.Nil(t, bySymbol["000001.SZ"].MarketCap, "列表读面同样不得把 NULL 折成 0")
	require.NotNil(t, bySymbol["000002.SZ"].MarketCap)
	assert.Equal(t, 0.0, *bySymbol["000002.SZ"].MarketCap)
	require.NotNil(t, bySymbol["600000.SH"].MarketCap)

	// 成分区间：nil = 仍在指数内；有值 = 调出日。
	// 权重三态（ADR-0015）：未披露 ⇒ SQL NULL ⇒ 读面编码成 0；已披露 ⇒ 原值。
	inDate := time.Date(2021, 1, 29, 0, 0, 0, 0, time.UTC)
	outDate := time.Date(2021, 7, 30, 0, 0, 0, 0, time.UTC)
	_, err = writer.ReplaceIndexConstituentHistory(ctx, "000300.SH", []ingest.ConstituentInterval{
		{IndexCode: "000300.SH", Symbol: "600519.SH", InDate: inDate},
		{IndexCode: "000300.SH", Symbol: "000001.SZ", InDate: inDate, OutDate: &outDate, Weight: weightOf(1.0)},
	})
	require.NoError(t, err)

	history, err := reader.IndexConstituentHistory(ctx, "000300.SH")
	require.NoError(t, err)
	intervals := make(map[string]market.IndexConstituent, len(history))
	for _, row := range history {
		intervals[row.Symbol] = row
	}
	assert.Nil(t, intervals["600519.SH"].OutDate, "仍在指数内 ⇒ out_date NULL ⇒ nil（不是零时刻）")
	require.NotNil(t, intervals["000001.SZ"].OutDate)
	assert.Equal(t, outDate, *intervals["000001.SZ"].OutDate)

	// 权重：未披露 ⇒ 库内 NULL ⇒ 读面 0（ADR-0015 的总编码）；已披露 ⇒ 原值。
	assert.Equal(t, 0.0, intervals["600519.SH"].Weight,
		"未披露权重必须落成 NULL 并由读面编码成 0（ADR-0015：0 是「未知」的唯一编码）")
	assert.InDelta(t, 1.0, intervals["000001.SZ"].Weight, 1e-9, "已披露权重读回原值")

	// 时点读面：仍在指数内的那一行 OutDate 仍是 nil（不折成零时刻）。
	live, err := reader.IndexConstituents(ctx, "000300.SH", inDate.AddDate(0, 1, 0))
	require.NoError(t, err)
	require.Len(t, live, 2)
	liveBySymbol := make(map[string]market.IndexConstituent, len(live))
	for _, row := range live {
		liveBySymbol[row.Symbol] = row
	}
	assert.Nil(t, liveBySymbol["600519.SH"].OutDate, "时点读面不得把 NULL 的调出日折成零时刻")
	require.NotNil(t, liveBySymbol["000001.SZ"].OutDate)
	assert.Equal(t, outDate, *liveBySymbol["000001.SZ"].OutDate)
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
