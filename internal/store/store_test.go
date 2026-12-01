package store

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ruoxizhnya/tellurion-contracts/domain/market"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion-data/internal/normalize"
	"tellurion-data/internal/serving"
)

// fakeDB 记录 SQL/参数并按预置行返回，让 SQL 装配可在无库环境下验证。
type fakeDB struct {
	lastSQL  string
	lastArgs []any
	rows     [][]any
	err      error
}

func (f *fakeDB) Query(_ context.Context, sql string, args ...any) (Rows, error) {
	f.lastSQL = sql
	f.lastArgs = args
	if f.err != nil {
		return nil, f.err
	}
	return &fakeRows{data: f.rows}, nil
}

type fakeRows struct {
	data [][]any
	pos  int
	cur  []any
	err  error
}

func (r *fakeRows) Next() bool {
	if r.pos >= len(r.data) {
		return false
	}
	r.cur = r.data[r.pos]
	r.pos++
	return true
}

func (r *fakeRows) Scan(dest ...any) error {
	if len(dest) != len(r.cur) {
		return fmt.Errorf("fake rows: %d dests for %d columns", len(dest), len(r.cur))
	}
	for i := range dest {
		if err := assign(dest[i], r.cur[i]); err != nil {
			return err
		}
	}
	return nil
}

func (r *fakeRows) Err() error { return r.err }
func (r *fakeRows) Close()     {}

// assign 只支持本包 port 真正用到的目标类型；新增列时必须在这里加一种，
// 否则测试会以「不支持的目标类型」失败——这正是我们要的提醒。
func assign(dest, src any) error {
	target := reflect.ValueOf(dest)
	if target.Kind() != reflect.Ptr || target.IsNil() {
		return fmt.Errorf("fake rows: dest must be a non-nil pointer, got %T", dest)
	}
	if src == nil {
		// 可空列：目标必须是 **T（指针的指针），赋 nil 表示 SQL NULL。
		if target.Elem().Kind() != reflect.Ptr {
			return fmt.Errorf("fake rows: NULL into non-pointer dest %T", dest)
		}
		target.Elem().Set(reflect.Zero(target.Elem().Type()))
		return nil
	}

	elem := target.Elem()
	value := reflect.ValueOf(src)
	if value.Type().AssignableTo(elem.Type()) {
		elem.Set(value)
		return nil
	}
	// **time.Time 收 time.Time：取地址即可（模拟 pgx 对可空时间列的扫描）。
	if elem.Kind() == reflect.Ptr && value.Type().AssignableTo(elem.Type().Elem()) {
		p := reflect.New(elem.Type().Elem())
		p.Elem().Set(value)
		elem.Set(p)
		return nil
	}
	return fmt.Errorf("fake rows: cannot assign %T to %T", src, dest)
}

func newStore(t *testing.T, db Querier) *Store {
	t.Helper()
	s, err := New(db, Options{MarketSchema: "market"})
	require.NoError(t, err)
	return s
}

func day(y int, m time.Month, d int) time.Time {
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// ─── BarSource ────────────────────────────────────────────────

func TestReadBars_DailyUsesStoredVisibleAt(t *testing.T) {
	visible := time.Date(2026, 1, 15, 7, 0, 0, 0, time.UTC) // 北京 15:00
	db := &fakeDB{rows: [][]any{{
		"600519.SH", day(2026, 1, 15), 1.0, 2.0, 0.5, 1.5, 100.0, 150.0, 3, visible,
	}}}
	s := newStore(t, db)

	bars, err := s.ReadBars(context.Background(), []string{"600519.SH"}, day(2026, 1, 1), day(2026, 1, 31), market.Freq1d)
	require.NoError(t, err)
	require.Len(t, bars, 1)

	assert.Contains(t, db.lastSQL, "market.ohlcv_daily_qfq")
	assert.Contains(t, db.lastSQL, "visible_at", "可见时刻必须从列里取，不许现场按 trade_date 推")
	assert.Equal(t, market.Freq1d, bars[0].Frequency)
	assert.Equal(t, visible, bars[0].VisibleAt)
	assert.Equal(t, "600519.SH", bars[0].Symbol)
}

// 列值为 NULL ⇒ VisibleAt 零值，让 PIT 闸门整批拒收（fail-closed）。
// 这条测试是「不许顺手补一个看起来合理的时刻」的第二条腿。
func TestReadBars_MissingVisibleAtPropagatesToPITRejection(t *testing.T) {
	db := &fakeDB{rows: [][]any{{
		"600519.SH", day(2026, 1, 15), 1.0, 2.0, 0.5, 1.5, 100.0, 150.0, 3, nil,
	}}}
	s := newStore(t, db)

	bars, err := s.ReadBars(context.Background(), []string{"600519.SH"}, day(2026, 1, 1), day(2026, 1, 31), market.Freq1d)
	require.NoError(t, err)
	require.Len(t, bars, 1)
	assert.True(t, bars[0].VisibleAt.IsZero())

	_, err = normalize.VisibleAsOf(bars, day(2026, 2, 1))
	require.Error(t, err)
	assert.ErrorIs(t, err, normalize.ErrVisibleAtMissing)
}

func TestReadBars_MinuteMapsAmountToTurnover(t *testing.T) {
	ts := time.Date(2026, 1, 15, 1, 30, 0, 0, time.UTC)
	visible := ts.Add(time.Minute)
	db := &fakeDB{rows: [][]any{{"600519.SH", ts, 1.0, 2.0, 0.5, 1.5, 10.0, 1500.0, visible}}}
	s := newStore(t, db)

	bars, err := s.ReadBars(context.Background(), []string{"600519.SH"}, ts.Add(-time.Hour), ts.Add(time.Hour), market.Freq1m)
	require.NoError(t, err)
	require.Len(t, bars, 1)
	assert.Contains(t, db.lastSQL, "market.ohlcv_minute")
	assert.Equal(t, market.Freq1m, bars[0].Frequency)
	require.NotNil(t, bars[0].Turnover)
	assert.Equal(t, 1500.0, *bars[0].Turnover)
	assert.Equal(t, visible, bars[0].VisibleAt)
}

// 15m 必须由 aggregator 从 1m 聚合；port 直接拒绝，不许把 1m 贴成 15m。
func TestReadBars_Rejects15m(t *testing.T) {
	s := newStore(t, &fakeDB{})
	_, err := s.ReadBars(context.Background(), []string{"600519.SH"}, day(2026, 1, 1), day(2026, 1, 31), market.Freq15m)
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrUnsupportedFrequency)
}

func TestReadBars_EmptySymbolsSkipsQuery(t *testing.T) {
	db := &fakeDB{}
	s := newStore(t, db)
	bars, err := s.ReadBars(context.Background(), nil, day(2026, 1, 1), day(2026, 1, 31), market.Freq1d)
	require.NoError(t, err)
	assert.Empty(t, bars)
	assert.Empty(t, db.lastSQL, "空票池不该发查询")
}

// ─── I-V30.P1 · store 读面 PIT 闸门 ──────────────────────────

// TestPITGate 是 `I-V30.P1` / `E-V30-3` 的判据
// （`go test ./internal/store -run TestPITGate -v`）。
//
// 它钉住读面闸门的四条：① 按 `knowledge_time <= as_of` 过滤；② 缺
// knowledge_time 的行被排除**且被计数**（不静默丢行）；③ 零 as_of fail-closed
// 且不发查询（不读墙钟、不猜「现在」）；④ `event_time` 不参与判定。
func TestPITGate(t *testing.T) {
	asOf := time.Date(2026, 1, 15, 7, 0, 0, 0, time.UTC) // 北京 15:00

	t.Run("filters by knowledge time and counts every dropped row", func(t *testing.T) {
		db := &fakeDB{rows: [][]any{
			{"600519.SH", day(2026, 1, 13), 1.0, 2.0, 0.5, 1.5, 100.0, 150.0, 3, asOf.Add(-48 * time.Hour)},
			{"600519.SH", day(2026, 1, 15), 1.0, 2.0, 0.5, 1.5, 100.0, 150.0, 3, asOf}, // 恰好 = as_of ⇒ 可见
			{"600519.SH", day(2026, 1, 16), 1.0, 2.0, 0.5, 1.5, 100.0, 150.0, 3, asOf.Add(time.Nanosecond)},
			{"600519.SH", day(2026, 1, 17), 1.0, 2.0, 0.5, 1.5, 100.0, 150.0, 3, nil}, // 缺可见时刻
		}}
		s := newStore(t, db)

		read, err := s.ReadBarsAsOf(context.Background(), []string{"600519.SH"},
			day(2026, 1, 1), day(2026, 1, 31), market.Freq1d, asOf)
		require.NoError(t, err)

		require.Len(t, read.Bars, 2, "未来行与缺时刻行都不得出现在结果里")
		assert.Equal(t, day(2026, 1, 13), read.Bars[0].Date)
		assert.Equal(t, day(2026, 1, 15), read.Bars[1].Date, "knowledge_time 恰好等于 as_of ⇒ 可见")
		assert.Equal(t, 2, read.PIT.Visible)
		assert.Equal(t, 1, read.PIT.DroppedFuture)
		assert.Equal(t, 1, read.PIT.DroppedUnknown)
		assert.Equal(t, 2, read.PIT.Dropped())
		assert.Equal(t, asOf, read.PIT.AsOf)
		assert.Equal(t, 4, read.PIT.Visible+read.PIT.Dropped(), "行数必须可对账：不许静默丢行")
		assert.Contains(t, db.lastSQL, "visible_at", "可见时刻必须从列里取")
		assert.NotContains(t, db.lastSQL, "event_time", "读面不许引入第二套 event_time 列")
	})

	t.Run("event time never decides visibility", func(t *testing.T) {
		db := &fakeDB{rows: [][]any{
			// 事实发生日已在 as_of 之后，但当晚就可知 ⇒ 必须保留。
			{"600519.SH", day(2026, 1, 16), 1.0, 2.0, 0.5, 1.5, 100.0, 150.0, 3, asOf.Add(-time.Hour)},
			// 事实发生日远在 as_of 之前，但三天后才入库 ⇒ 必须挡下。
			{"600519.SH", day(2026, 1, 10), 1.0, 2.0, 0.5, 1.5, 100.0, 150.0, 3, asOf.Add(72 * time.Hour)},
		}}
		s := newStore(t, db)

		read, err := s.ReadBarsAsOf(context.Background(), []string{"600519.SH"},
			day(2026, 1, 1), day(2026, 1, 31), market.Freq1d, asOf)
		require.NoError(t, err)

		require.Len(t, read.Bars, 1)
		assert.Equal(t, day(2026, 1, 16), read.Bars[0].Date,
			"判定只看 knowledge_time：event_time 晚于 as_of 不影响可见")
		assert.Equal(t, 1, read.PIT.DroppedFuture,
			"event_time 早于 as_of 但 knowledge_time 晚于它，仍必须挡下")
	})

	t.Run("zero as_of fails closed before any query", func(t *testing.T) {
		db := &fakeDB{rows: [][]any{
			{"600519.SH", day(2026, 1, 15), 1.0, 2.0, 0.5, 1.5, 100.0, 150.0, 3, asOf},
		}}
		s := newStore(t, db)

		_, err := s.ReadBarsAsOf(context.Background(), []string{"600519.SH"},
			day(2026, 1, 1), day(2026, 1, 31), market.Freq1d, time.Time{})
		require.ErrorIs(t, err, ErrPITAsOfRequired)
		assert.Empty(t, db.lastSQL, "拿不到 as_of 就不该发查询（不读墙钟、不猜现在）")
	})

	t.Run("minute reads are gated too", func(t *testing.T) {
		ts := time.Date(2026, 1, 15, 1, 30, 0, 0, time.UTC)
		db := &fakeDB{rows: [][]any{
			{"600519.SH", ts, 1.0, 2.0, 0.5, 1.5, 10.0, 1500.0, ts.Add(time.Minute)},                      // 09:31 SH 可见
			{"600519.SH", ts.Add(time.Minute), 1.0, 2.0, 0.5, 1.5, 10.0, 1500.0, ts.Add(2 * time.Minute)}, // 09:32 SH 可见
		}}
		s := newStore(t, db)

		read, err := s.ReadBarsAsOf(context.Background(), []string{"600519.SH"},
			ts.Add(-time.Hour), ts.Add(time.Hour), market.Freq1m, ts.Add(time.Minute))
		require.NoError(t, err)

		require.Len(t, read.Bars, 1)
		assert.Equal(t, ts, read.Bars[0].Date)
		assert.Equal(t, 1, read.PIT.DroppedFuture)
		assert.Contains(t, db.lastSQL, "market.ohlcv_minute")
		assert.Contains(t, db.lastSQL, "visible_at")
	})

	t.Run("15m is rejected like the raw read", func(t *testing.T) {
		s := newStore(t, &fakeDB{})
		_, err := s.ReadBarsAsOf(context.Background(), []string{"600519.SH"},
			day(2026, 1, 1), day(2026, 1, 31), market.Freq15m, asOf)
		require.ErrorIs(t, err, ErrUnsupportedFrequency)
	})

	t.Run("empty universe skips the query and reports zero", func(t *testing.T) {
		db := &fakeDB{}
		s := newStore(t, db)
		read, err := s.ReadBarsAsOf(context.Background(), nil, day(2026, 1, 1), day(2026, 1, 31), market.Freq1d, asOf)
		require.NoError(t, err)
		assert.Empty(t, read.Bars)
		assert.Empty(t, db.lastSQL)
		assert.Zero(t, read.PIT.Dropped())
	})

	t.Run("propagates read errors", func(t *testing.T) {
		s := newStore(t, &fakeDB{err: errors.New("boom")})
		_, err := s.ReadBarsAsOf(context.Background(), []string{"600519.SH"},
			day(2026, 1, 1), day(2026, 1, 31), market.Freq1d, asOf)
		require.Error(t, err)
	})

	t.Run("gate itself refuses a zero as_of", func(t *testing.T) {
		_, err := PITGate(nil, time.Time{})
		require.ErrorIs(t, err, ErrPITAsOfRequired)

		read, err := PITGate([]market.OHLCV{dailyBarForGate("600519.SH", day(2026, 1, 15), asOf)}, asOf)
		require.NoError(t, err)
		assert.Len(t, read.Bars, 1)
		assert.Equal(t, 1, read.PIT.Visible)
	})
}

func dailyBarForGate(symbol string, tradeDate, visibleAt time.Time) market.OHLCV {
	return market.OHLCV{Symbol: symbol, Date: tradeDate, Close: 1, Frequency: market.Freq1d, VisibleAt: visibleAt}
}

// ─── TradingCalendar ─────────────────────────────────────────

func TestTradingDays_FiltersAndNormalisesToUTCDate(t *testing.T) {
	db := &fakeDB{rows: [][]any{
		{time.Date(2026, 1, 5, 8, 0, 0, 0, time.FixedZone("CST", 8*3600))},
		{day(2026, 1, 6)},
	}}
	s := newStore(t, db)

	days, err := s.TradingDays(context.Background(), day(2026, 1, 1), day(2026, 1, 31))
	require.NoError(t, err)
	require.Len(t, days, 2)
	assert.Contains(t, db.lastSQL, "is_trading_day", "休市日不能进日历轴")
	assert.Equal(t, day(2026, 1, 5), days[0])
	assert.Equal(t, day(2026, 1, 6), days[1])
}

// ─── DataVersioner ───────────────────────────────────────────

func TestDataVersion_IsWatermarkPlusCount(t *testing.T) {
	db := &fakeDB{rows: [][]any{{"2026-10-23", int64(3926510)}}}
	s := newStore(t, db)

	got, err := s.DataVersion(context.Background(), market.Freq1d)
	require.NoError(t, err)
	assert.Equal(t, "1d:2026-10-23+n=3926510", got)
	assert.Contains(t, db.lastSQL, "market.ohlcv_daily_qfq")
}

// 15m 不物化 ⇒ 水位取 1m；两处映射若各自写一份，这里会先红。
func TestDataVersion_15mUsesMinuteWatermark(t *testing.T) {
	db := &fakeDB{rows: [][]any{{"2026-10-23 15:00:00+08", int64(9)}}}
	s := newStore(t, db)

	got, err := s.DataVersion(context.Background(), market.Freq15m)
	require.NoError(t, err)
	assert.Equal(t, "1m:2026-10-23 15:00:00+08+n=9", got)
	assert.Contains(t, db.lastSQL, "market.ohlcv_minute")
}

// 空表返回空串 ⇒ resolve 200 + 空 `data_version`（未登记）——不编 `1d:0`。
func TestDataVersion_EmptyTableIsEmptyNotFake(t *testing.T) {
	s := newStore(t, &fakeDB{rows: [][]any{{"", int64(0)}}})
	got, err := s.DataVersion(context.Background(), market.Freq1d)
	require.NoError(t, err)
	assert.Empty(t, got)
}

func TestDataVersion_RejectsUnknownFrequency(t *testing.T) {
	s := newStore(t, &fakeDB{})
	_, err := s.DataVersion(context.Background(), market.Frequency("7m"))
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrUnsupportedFrequency)
}

// 成分区间读面：不做 as-of 过滤，按 in_date 排序（票池解析要自己筛区间）。
func TestIndexConstituentHistoryReturnsAllIntervals(t *testing.T) {
	in := day(2021, 1, 29)
	out := day(2021, 6, 30)
	db := &fakeDB{rows: [][]any{
		{int64(1), "000300.SH", "000001.SZ", in, out, 1.0},
		{int64(2), "000300.SH", "600519.SH", in, nil, 3.1},
	}}
	s := newStore(t, db)

	rows, err := s.IndexConstituentHistory(context.Background(), "000300.SH")
	require.NoError(t, err)
	require.Len(t, rows, 2)
	assert.Equal(t, "000001.SZ", rows[0].Symbol)
	require.NotNil(t, rows[0].OutDate)
	assert.Equal(t, out, *rows[0].OutDate)
	assert.Nil(t, rows[1].OutDate, "仍在指数内 ⇒ out_date 是 SQL NULL ⇒ nil，不是零时刻")
	assert.Contains(t, db.lastSQL, "ORDER BY in_date")
	assert.Contains(t, db.lastSQL, "index_code = $1")
}

// coverage：只有「存在 out_date 非空行」才允许报 PIT 可用。
func TestIndexConstituentCoverageRequiresDerivedIntervals(t *testing.T) {
	in := day(2021, 1, 29)
	db := &fakeDB{rows: [][]any{{in, true}}}
	s := newStore(t, db)
	from, ok, err := s.IndexConstituentCoverage(context.Background(), "000300.SH")
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, in, from)

	db = &fakeDB{rows: [][]any{{in, false}}}
	s = newStore(t, db)
	_, ok, err = s.IndexConstituentCoverage(context.Background(), "000300.SH")
	require.NoError(t, err)
	assert.False(t, ok, "单期快照不能报 PIT 可用")

	db = &fakeDB{rows: [][]any{{nil, nil}}}
	s = newStore(t, db)
	_, ok, err = s.IndexConstituentCoverage(context.Background(), "000300.SH")
	require.NoError(t, err)
	assert.False(t, ok, "空表不能报 PIT 可用")
}

// ─── UniverseResolver ────────────────────────────────────────

// seqDB 按**调用顺序**返回不同结果：ResolveUniverse 现在先取成分、再取
// 区间覆盖，同一 fake 不能两次回同一批行（列数都对不上）。
type seqDB struct {
	sqls    []string
	args    [][]any
	batches [][][]any
	calls   int
}

func (f *seqDB) Query(_ context.Context, sql string, args ...any) (Rows, error) {
	f.sqls = append(f.sqls, sql)
	f.args = append(f.args, args)
	idx := f.calls
	f.calls++
	if idx >= len(f.batches) {
		return &fakeRows{}, nil
	}
	return &fakeRows{data: f.batches[idx]}, nil
}

func TestResolveUniverse_ExplicitSymbolsAreNormalised(t *testing.T) {
	db := &fakeDB{}
	s := newStore(t, db)

	got, err := s.ResolveUniverse(context.Background(), serving.UniverseRequest{
		Symbols: []string{" 600519.SH ", "000001.SZ", "600519.SH", ""},
		AsOf:    day(2026, 1, 15),
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"000001.SZ", "600519.SH"}, got.Symbols)
	assert.True(t, got.PITEligible, "显式 symbols 由调用方给定，解析层不引入前视")
	assert.Empty(t, db.lastSQL)
}

// 别名展开 + as-of 语义必须落到 SQL：这是幸存者偏差的唯一防线。
func TestResolveUniverse_AliasExpandsWithAsOfFilter(t *testing.T) {
	db := &seqDB{batches: [][][]any{
		{{"600519.SH"}, {"000001.SZ"}},
		{{day(2021, 1, 29), true}},
	}}
	s := newStore(t, db)

	got, err := s.ResolveUniverse(context.Background(), serving.UniverseRequest{
		Name: "csi300", AsOf: day(2026, 1, 15), Today: day(2026, 11, 30),
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"000001.SZ", "600519.SH"}, got.Symbols)
	require.Len(t, db.sqls, 2, "先取时点成分，再取区间覆盖")
	assert.Contains(t, db.sqls[0], "market.index_constituents")
	assert.Contains(t, db.sqls[0], "in_date <= $2")
	assert.Contains(t, db.sqls[0], "out_date IS NULL OR out_date > $2",
		"as-of 过滤：退市/调出的成分不能在 as_of 之后继续参与")
	assert.Contains(t, db.sqls[1], "bool_or(out_date IS NOT NULL)",
		"PIT 判据必须看「是否已有派生区间」，不是查一张快照就算数")
	assert.Equal(t, "000300.SH", db.args[0][0], "csi300 必须展开成库里的 000300.SH")
}

// 历史区间内：已有派生区间且 as_of ∈ [history_from, today] ⇒ PIT 可用。
// 这是 DATA-INDEX-CONSTITUENTS-HISTORY 回填后 /datasets/resolve 应该给的口径。
func TestResolveUniverse_HistoricalIndexIsPITEligible(t *testing.T) {
	db := &seqDB{batches: [][][]any{
		{{"600519.SH"}},
		{{day(2021, 1, 29), true}},
	}}
	s := newStore(t, db)

	got, err := s.ResolveUniverse(context.Background(), serving.UniverseRequest{
		IndexCode: "000300.SH", AsOf: day(2024, 6, 28), Today: day(2026, 11, 30),
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"600519.SH"}, got.Symbols)
	assert.True(t, got.PITEligible,
		"区间行已派生且 as_of 落在 [history_from, today] 内，必须报 PIT 可用")
}

// 区间外两边都不算可还原：早于 history_from 是「未知」（不是空池），
// 晚于 today 是在问未来的成分 —— 那份知识不存在。
func TestResolveUniverse_AsOfOutsideHistoryIsNotPITEligible(t *testing.T) {
	for _, tc := range []struct {
		name string
		asOf time.Time
	}{
		{"早于 history_from", day(2020, 12, 31)},
		{"晚于 today", day(2026, 12, 1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := &seqDB{batches: [][][]any{
				{{"600519.SH"}},
				{{day(2021, 1, 29), true}},
			}}
			s := newStore(t, db)

			got, err := s.ResolveUniverse(context.Background(), serving.UniverseRequest{
				IndexCode: "000300.SH", AsOf: tc.asOf, Today: day(2026, 11, 30),
			})
			require.NoError(t, err)
			assert.False(t, got.PITEligible, "%s 不能报 PIT 可用", tc.name)
		})
	}
}

// 只有单期快照（没有 out_date 非空行）的指数：即便 as_of 看着「在范围内」
// 也不能报 PIT 可用 —— 那是当月快照冒充历史。
func TestResolveUniverse_NoDerivedIntervalsIsNotPITEligible(t *testing.T) {
	db := &seqDB{batches: [][][]any{
		{{"600519.SH"}},
		{{day(2021, 1, 29), false}},
	}}
	s := newStore(t, db)

	got, err := s.ResolveUniverse(context.Background(), serving.UniverseRequest{
		IndexCode: "000016.SH", AsOf: day(2024, 6, 28), Today: day(2026, 11, 30),
	})
	require.NoError(t, err)
	assert.False(t, got.PITEligible, "无派生区间只能报 false（单期快照 ≠ 历史区间）")
}

func TestResolveUniverse_UnknownNameFailsClosed(t *testing.T) {
	s := newStore(t, &fakeDB{})
	_, err := s.ResolveUniverse(context.Background(), serving.UniverseRequest{
		Name: "csi1000", AsOf: day(2026, 1, 15),
	})
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrUnknownUniverse)
}

// 成分是时变的：没有 as_of 就不解析，不拿「今天」顶替。
func TestResolveUniverse_RequiresAsOf(t *testing.T) {
	s := newStore(t, &fakeDB{})
	_, err := s.ResolveUniverse(context.Background(), serving.UniverseRequest{Name: "csi300"})
	require.Error(t, err)
	assert.ErrorIs(t, err, serving.ErrMissingParameter)
}

// ─── 装配 ───────────────────────────────────────────────────

func TestNew_DefaultSchemaIsPublic(t *testing.T) {
	s, err := New(&fakeDB{}, Options{})
	require.NoError(t, err)
	assert.Equal(t, "public", s.prefix)
}

func TestNew_RejectsNilQuerierAndDottedSchema(t *testing.T) {
	_, err := New(nil, Options{})
	require.Error(t, err)

	_, err = New(&fakeDB{}, Options{MarketSchema: "market.x"})
	require.Error(t, err)
}

// 请求级失败必须能被 HTTP 面识别成 400（不是 500）：两个 port 哨兵都把
// serving.ErrInvalidParameter 包在里面。这条测试钉住分诊语义。
func TestPortErrors_MapToInvalidParameter(t *testing.T) {
	assert.ErrorIs(t, ErrUnsupportedFrequency, serving.ErrInvalidParameter)
	assert.ErrorIs(t, ErrUnknownUniverse, serving.ErrInvalidParameter)
}

// 表前缀是过渡开关：空串 → public（今天），"market" → 目标。
func TestTablePrefix_SwitchesBetweenTargetAndToday(t *testing.T) {
	today, err := New(&fakeDB{}, Options{MarketSchema: ""})
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(today.table("ohlcv_daily_qfq"), "public."))

	target, err := New(&fakeDB{}, Options{MarketSchema: "market"})
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(target.table("ohlcv_daily_qfq"), "market."))
}
