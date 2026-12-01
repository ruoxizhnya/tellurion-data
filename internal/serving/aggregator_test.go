package serving

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/ruoxizhnya/tellurion-contracts/domain/market"
	contracts "github.com/ruoxizhnya/tellurion-contracts/engine"
	"github.com/stretchr/testify/require"

	"tellurion-data/internal/normalize"
)

// ─── 测试替身 ──────────────────────────────────────────────────

type fakeUniverse struct {
	symbols     []string
	pitEligible bool
	err         error
	calls       int
	got         UniverseRequest
}

func (f *fakeUniverse) ResolveUniverse(_ context.Context, req UniverseRequest) (UniverseResolution, error) {
	f.calls++
	f.got = req
	return UniverseResolution{Symbols: append([]string(nil), f.symbols...), PITEligible: f.pitEligible}, f.err
}

type fakeCalendar struct {
	days  []time.Time
	err   error
	calls int
}

func (f *fakeCalendar) TradingDays(_ context.Context, _, _ time.Time) ([]time.Time, error) {
	f.calls++
	return append([]time.Time(nil), f.days...), f.err
}

type fakeVersion struct {
	version string
	err     error
	calls   int
	gotFreq market.Frequency
}

func (f *fakeVersion) DataVersion(_ context.Context, frequency market.Frequency) (string, error) {
	f.calls++
	f.gotFreq = frequency
	return f.version, f.err
}

type fakeBars struct {
	bars    []market.OHLCV
	err     error
	calls   int
	gotFreq market.Frequency
	gotFrom time.Time
	gotTo   time.Time
	gotSyms []string

	// 带闸门读面（ReadBarsAsOf）的调用痕迹与要回报的计量。
	asOfCalls int
	gotAsOf   time.Time
	pit       PITReport
}

func (f *fakeBars) ReadBars(_ context.Context, symbols []string, from, to time.Time, frequency market.Frequency) ([]market.OHLCV, error) {
	f.calls++
	f.gotSyms = append([]string(nil), symbols...)
	f.gotFrom, f.gotTo, f.gotFreq = from, to, frequency
	return append([]market.OHLCV(nil), f.bars...), f.err
}

// ReadBarsAsOf 只记录调用并把预置计量原样回报：闸门行为由
// `internal/store.TestPITGate` 钉住，这里测的是「供给面真的走了闸门读面」。
func (f *fakeBars) ReadBarsAsOf(_ context.Context, symbols []string, from, to time.Time, frequency market.Frequency, asOf time.Time) (BarRead, error) {
	f.calls++
	f.asOfCalls++
	f.gotSyms = append([]string(nil), symbols...)
	f.gotFrom, f.gotTo, f.gotFreq = from, to, frequency
	f.gotAsOf = asOf
	report := f.pit
	report.AsOf = asOf
	if report.Visible == 0 && report.Dropped() == 0 {
		report.Visible = len(f.bars)
	}
	return BarRead{Bars: append([]market.OHLCV(nil), f.bars...), PIT: report}, f.err
}

// ─── 装配 ─────────────────────────────────────────────────────

func utcDay(year int, month time.Month, day int) time.Time {
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}

// shTimestamp 返回 Asia/Shanghai 下的时刻（用于日内用例）。
func shTimestamp(hour, minute int) time.Time {
	return time.Date(2026, 10, 22, hour, minute, 0, 0, market.AsiaShanghai)
}

func dailyBar(symbol string, tradeDate time.Time, close float64) market.OHLCV {
	turnover := 10000.0
	tradeDays := 1
	return market.OHLCV{
		Symbol:    symbol,
		Date:      tradeDate,
		Open:      close - 1,
		High:      close + 1,
		Low:       close - 2,
		Close:     close,
		Volume:    1000,
		Turnover:  &turnover,
		TradeDays: &tradeDays,
		Frequency: market.Freq1d,
		VisibleAt: market.DailyVisibleAt(tradeDate),
	}
}

func minuteBar(symbol string, start time.Time, close float64) market.OHLCV {
	turnover := 1000.0
	return market.OHLCV{
		Symbol:    symbol,
		Date:      start,
		Open:      close - 1,
		High:      close + 1,
		Low:       close - 2,
		Close:     close,
		Volume:    100,
		Turnover:  &turnover,
		Frequency: market.Freq1m,
		VisibleAt: market.IntradayVisibleAt(start, 1),
	}
}

type harness struct {
	uni   *fakeUniverse
	cal   *fakeCalendar
	ver   *fakeVersion
	bars  *fakeBars
	cache *Cache
	agg   *Aggregator
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{
		uni:   &fakeUniverse{symbols: []string{"600000.SH"}},
		cal:   &fakeCalendar{days: []time.Time{utcDay(2026, 10, 22), utcDay(2026, 10, 23)}},
		ver:   &fakeVersion{version: "1d:2026-10-22+n=2"},
		bars:  &fakeBars{bars: []market.OHLCV{dailyBar("600000.SH", utcDay(2026, 10, 22), 10)}},
		cache: NewCache(),
	}
	var err error
	h.agg, err = New(Options{
		Bars:     h.bars,
		Universe: h.uni,
		Calendar: h.cal,
		Versions: h.ver,
		Cache:    h.cache,
	})
	require.NoError(t, err)
	return h
}

func baseRequest() ResolveRequest {
	return ResolveRequest{
		Universe:   "csi300",
		From:       utcDay(2026, 10, 22),
		To:         utcDay(2026, 10, 23),
		Frequency:  market.Freq1d,
		Adjustment: "qfq",
		AsOf:       utcDay(2026, 10, 24),
	}
}

// ─── Resolve ──────────────────────────────────────────────────

// Today 是 PIT 判据的上界，由装配层注入的时钟给出 —— port 实现不读钟。
// 时钟没注入时必须退回真实时间，而不是留一个零值悄悄放行「未来 as_of」。
func TestResolve_UniverseGetsTodayFromInjectedClock(t *testing.T) {
	frozen := time.Date(2026, 11, 30, 9, 41, 0, 0, time.UTC)
	h := &harness{
		uni:   &fakeUniverse{symbols: []string{"600000.SH"}},
		cal:   &fakeCalendar{days: []time.Time{utcDay(2026, 10, 22), utcDay(2026, 10, 23)}},
		ver:   &fakeVersion{version: "1d:2026-10-22+n=2"},
		bars:  &fakeBars{bars: []market.OHLCV{dailyBar("600000.SH", utcDay(2026, 10, 22), 10)}},
		cache: NewCache(),
	}
	agg, err := New(Options{
		Bars:     h.bars,
		Universe: h.uni,
		Calendar: h.cal,
		Versions: h.ver,
		Cache:    h.cache,
		Now:      func() time.Time { return frozen },
	})
	require.NoError(t, err)
	h.agg = agg

	_, err = h.agg.Resolve(context.Background(), baseRequest())
	require.NoError(t, err)
	require.True(t, h.uni.got.Today.Equal(utcDay(2026, 11, 30)),
		"Today 必须来自注入的时钟并截到 UTC 日期，实为 %v", h.uni.got.Today)
}

func TestResolve_IsDeterministicAndEchoesMetadata(t *testing.T) {
	h := newHarness(t)
	req := baseRequest()

	first, err := h.agg.Resolve(context.Background(), req)
	require.NoError(t, err)
	second, err := h.agg.Resolve(context.Background(), req)
	require.NoError(t, err)
	require.Equal(t, first, second, "同输入必须同 hash 同 metadata")
	require.NotEmpty(t, first.Hash)

	meta := first.Metadata
	require.Equal(t, []string{"600000.SH"}, meta.Universe)
	require.Equal(t, contracts.UniverseHash([]string{"600000.SH"}), meta.UniverseHash)
	require.True(t, meta.WindowStart.Equal(req.From))
	require.True(t, meta.WindowEnd.Equal(req.To))
	require.Equal(t, "1d", meta.Frequency)
	require.True(t, strings.HasPrefix(meta.DataVersion, "1d:2026-10-22+n=2#c="),
		"data_version = 批次坐标 + 内容指纹（DATA-V2-DATA-VERSION-SEMANTICS），实为 %s", meta.DataVersion)
	require.True(t, IsRegisteredDataVersion(meta.DataVersion))
	require.Equal(t, contracts.CalendarHash(h.cal.days), meta.CalendarHash)
	require.Equal(t, "qfq", meta.AdjustmentBasis)
	require.True(t, meta.AsOf.Equal(req.AsOf))
	require.Equal(t, "csi300", h.uni.got.Name)
	require.True(t, h.uni.got.AsOf.Equal(req.AsOf), "as_of 必须透传给票池解析，否则会有幸存者偏差")
	require.Equal(t, market.Freq1d, h.bars.gotFreq, "请求 1d 时直接读日线表")
	require.Equal(t, 2, h.bars.calls, "每次 Resolve 都会取数（缓存按 hash 寻址，不短路 Resolve）")
}

func TestResolve_HashCoversEveryFrozenComponent(t *testing.T) {
	baseline := newHarness(t)
	base, err := baseline.agg.Resolve(context.Background(), baseRequest())
	require.NoError(t, err)

	cases := []struct {
		name   string
		mutate func(h *harness, req *ResolveRequest)
	}{
		{"universe", func(h *harness, _ *ResolveRequest) {
			h.uni.symbols = []string{"600000.SH", "600001.SH"}
		}},
		{"window", func(_ *harness, req *ResolveRequest) { req.To = utcDay(2026, 10, 24) }},
		{"frequency", func(h *harness, req *ResolveRequest) {
			req.Frequency = market.Freq1m
			req.AsOf = shTimestamp(10, 0)
			h.bars.bars = []market.OHLCV{minuteBar("600000.SH", shTimestamp(9, 30), 10)}
		}},
		{"data_version", func(h *harness, _ *ResolveRequest) { h.ver.version = "batch-2026-10-23" }},
		{"calendar", func(h *harness, _ *ResolveRequest) {
			h.cal.days = []time.Time{utcDay(2026, 10, 22)}
		}},
		{"adjustment", func(_ *harness, req *ResolveRequest) { req.Adjustment = "hfq" }},
	}

	seen := map[string]string{base.Hash: "baseline"}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			req := baseRequest()
			tc.mutate(h, &req)
			got, err := h.agg.Resolve(context.Background(), req)
			require.NoError(t, err)
			require.NotEqual(t, base.Hash, got.Hash, "改动冻结六分量中的 %s 必须改变 dataset_snapshot_hash", tc.name)
			require.NotContains(t, seen, got.Hash, "不同分量不得撞同一个 hash")
			seen[got.Hash] = tc.name
		})
	}
}

// `as_of` 是求值坐标，不是身份：同内容、as_of 推进 ⇒ 两次都成功且 hash 不变；
// 内容变 ⇒ data_version 与 hash 都变，且不是 500
// （CORE/DATA-V2-SNAPSHOT-ASOF-NOT-IDENTITY）。
func TestResolve_AsOfIsNotIdentityAndContentChangeMintsNewHash(t *testing.T) {
	h := newHarness(t)
	req := baseRequest()
	first, err := h.agg.Resolve(context.Background(), req)
	require.NoError(t, err)

	// 同一份数据，as_of 推进一小时：内容未变 ⇒ 复用同一快照，不 500。
	req.AsOf = req.AsOf.Add(time.Hour)
	second, err := h.agg.Resolve(context.Background(), req)
	require.NoError(t, err, "as_of 不是身份，第二次 resolve 不许 snapshot_mismatch")
	require.Equal(t, first.Hash, second.Hash, "内容未变 ⇒ hash 不变")
	require.True(t, second.Metadata.AsOf.Equal(first.Metadata.AsOf),
		"快照的 as_of 记录首次物化的求值坐标，不随后续请求漂移")

	// 改一行：内容变 ⇒ data_version 变、hash 变，仍是成功响应而不是 500。
	h.bars.bars[0].Close = h.bars.bars[0].Close + 0.5
	third, err := h.agg.Resolve(context.Background(), req)
	require.NoError(t, err, "内容变化必须是新 hash，而不是 500")
	require.NotEqual(t, first.Hash, third.Hash)
	require.NotEqual(t, first.Metadata.DataVersion, third.Metadata.DataVersion)
	require.NotEqual(t, err, ErrSnapshotMismatch)
}

func TestResolve_PITDropsBarsNotYetVisible(t *testing.T) {
	h := newHarness(t)
	h.bars.bars = []market.OHLCV{
		dailyBar("600000.SH", utcDay(2026, 10, 22), 10),
		dailyBar("600000.SH", utcDay(2026, 10, 23), 11),
	}
	req := baseRequest()
	req.AsOf = market.DailyVisibleAt(utcDay(2026, 10, 22)) // 10-22 15:00 SH，恰好等于可见时刻

	res, err := h.agg.Resolve(context.Background(), req)
	require.NoError(t, err)

	ds, err := h.agg.Snapshot(res.Hash)
	require.NoError(t, err)
	series := ds.Bars["600000.SH"]
	require.Len(t, series, 1, "10-23 的 bar 在 10-22 收盘时不可见")
	require.True(t, series[0].Date.Equal(utcDay(2026, 10, 22)))
}

func TestResolve_RejectsBatchWithMissingVisibleAt(t *testing.T) {
	h := newHarness(t)
	bar := dailyBar("600000.SH", utcDay(2026, 10, 22), 10)
	bar.VisibleAt = time.Time{}
	h.bars.bars = []market.OHLCV{bar}

	_, err := h.agg.Resolve(context.Background(), baseRequest())
	require.ErrorIs(t, err, normalize.ErrVisibleAtMissing)
}

// 读面闸门报「有行缺 knowledge_time」⇒ 必须显式失败：那些行已被排除并计数，
// 不许当成「这几天没有数据」（ADR-049 D4：降级必须显式）。
func TestResolve_FailsClosedWhenTheGateDropsRowsWithoutKnowledgeTime(t *testing.T) {
	h := newHarness(t)
	h.bars.pit = PITReport{DroppedUnknown: 3}

	_, err := h.agg.Resolve(context.Background(), baseRequest())
	require.ErrorIs(t, err, ErrPITKnowledgeTimeMissing)
}

// 直接频率（1d）必须走带闸门的读面，且 as_of 透传到 port（闸门读的是真 as_of）；
// 15m 走原样读、先聚合后过滤，不得在读面提前过闸（否则会放出半桶）。
func TestResolve_DirectReadGoesThroughThePITGate(t *testing.T) {
	h := newHarness(t)
	req := baseRequest()
	res, err := h.agg.Resolve(context.Background(), req)
	require.NoError(t, err)

	require.Equal(t, 1, h.bars.asOfCalls, "1d 必须走 ReadBarsAsOf")
	require.True(t, h.bars.gotAsOf.Equal(req.AsOf), "as_of 必须原样透传到读面")
	require.NotEmpty(t, res.Hash)

	h15 := newHarness(t)
	h15.bars.bars = []market.OHLCV{minuteBar("600000.SH", shTimestamp(9, 30), 10)}
	req15 := baseRequest()
	req15.Frequency = market.Freq15m
	req15.AsOf = shTimestamp(15, 0)
	_, err = h15.agg.Resolve(context.Background(), req15)
	require.NoError(t, err)
	require.Zero(t, h15.bars.asOfCalls, "15m 不走闸门读面：先聚合后过滤")
	require.Equal(t, 1, h15.bars.calls)
}

func TestResolve_Aggregates15mFromOneMinute(t *testing.T) {
	h := newHarness(t)
	h.bars.bars = []market.OHLCV{
		minuteBar("600000.SH", shTimestamp(9, 30), 10),
		minuteBar("600000.SH", shTimestamp(9, 35), 10.5),
		minuteBar("600000.SH", shTimestamp(9, 45), 11),
		minuteBar("600000.SH", shTimestamp(9, 50), 12),
	}
	req := baseRequest()
	req.Frequency = market.Freq15m
	req.AsOf = shTimestamp(10, 15)

	res, err := h.agg.Resolve(context.Background(), req)
	require.NoError(t, err)
	require.Equal(t, market.Freq1m, h.bars.gotFreq, "15m 不物化：读 1m 再聚合")
	require.Equal(t, "15m", res.Metadata.Frequency)

	ds, err := h.agg.Snapshot(res.Hash)
	require.NoError(t, err)
	series := ds.Bars["600000.SH"]
	require.Len(t, series, 2)
	require.True(t, series[0].Date.Equal(shTimestamp(9, 30)))
	require.Equal(t, market.Freq15m, series[0].Frequency)
	require.Equal(t, 9.0, series[0].Open)
	require.Equal(t, 11.5, series[0].High)
	require.Equal(t, 8.0, series[0].Low)
	require.Equal(t, 10.5, series[0].Close)
	require.True(t, series[0].VisibleAt.Equal(shTimestamp(9, 45)))
}

func TestResolve_AggregatesBeforePITFiltering(t *testing.T) {
	h := newHarness(t)
	h.bars.bars = []market.OHLCV{
		minuteBar("600000.SH", shTimestamp(9, 30), 10),
		minuteBar("600000.SH", shTimestamp(9, 45), 11),
	}
	req := baseRequest()
	req.Frequency = market.Freq15m
	// 09:50：09:30 bucket（09:45 可见）已可见，09:45 bucket（10:00 可见）尚不可见。
	req.AsOf = shTimestamp(9, 50)

	res, err := h.agg.Resolve(context.Background(), req)
	require.NoError(t, err)

	ds, err := h.agg.Snapshot(res.Hash)
	require.NoError(t, err)
	series := ds.Bars["600000.SH"]
	require.Len(t, series, 1, "未到期的 bucket 不得返回半桶；先聚合后过滤才会得到完整首桶")
	require.True(t, series[0].Date.Equal(shTimestamp(9, 30)))
	require.Equal(t, 10.0, series[0].Close)
}

func TestResolve_RejectsSourceFrequencyContradiction(t *testing.T) {
	h := newHarness(t)
	h.bars.bars = []market.OHLCV{minuteBar("600000.SH", shTimestamp(9, 30), 10)}

	_, err := h.agg.Resolve(context.Background(), baseRequest())
	require.ErrorIs(t, err, normalize.ErrFrequencyMismatch)
}

func TestResolve_RejectsSymbolOutsideUniverse(t *testing.T) {
	h := newHarness(t)
	h.bars.bars = []market.OHLCV{dailyBar("999999.SH", utcDay(2026, 10, 22), 10)}

	_, err := h.agg.Resolve(context.Background(), baseRequest())
	require.ErrorIs(t, err, ErrUnexpectedSymbol)
	require.Contains(t, err.Error(), "999999.SH")
}

func TestResolve_MissingSymbolIsAbsentNotZeroFilled(t *testing.T) {
	h := newHarness(t)
	h.uni.symbols = []string{"600000.SH", "600001.SH"}
	h.bars.bars = []market.OHLCV{dailyBar("600000.SH", utcDay(2026, 10, 22), 10)}

	res, err := h.agg.Resolve(context.Background(), baseRequest())
	require.NoError(t, err)
	ds, err := h.agg.Snapshot(res.Hash)
	require.NoError(t, err)

	require.Contains(t, ds.Bars, "600000.SH")
	require.NotContains(t, ds.Bars, "600001.SH", "窗口内没数据的 symbol 直接缺席，不补空序列")
	require.Len(t, ds.Bars, 1)
}

func TestResolve_FailsClosedOnEmptyPorts(t *testing.T) {
	t.Run("empty universe", func(t *testing.T) {
		h := newHarness(t)
		h.uni.symbols = nil
		_, err := h.agg.Resolve(context.Background(), baseRequest())
		require.ErrorIs(t, err, ErrEmptyUniverse)
		require.Zero(t, h.bars.calls, "票池为空时不得取数")
	})
	t.Run("empty calendar", func(t *testing.T) {
		h := newHarness(t)
		h.cal.days = nil
		_, err := h.agg.Resolve(context.Background(), baseRequest())
		require.ErrorIs(t, err, ErrEmptyCalendar)
		require.Zero(t, h.bars.calls)
	})
	t.Run("blank data version is unregistered, not an error", func(t *testing.T) {
		// DATA-V2-RESOLVE-AUTH：没有版本是可降级的「未登记」，不是失败。
		// 空串原样进 hash 分量；core 靠 200 + 空串区分鉴权失败。
		h := newHarness(t)
		h.ver.version = "   "
		res, err := h.agg.Resolve(context.Background(), baseRequest())
		require.NoError(t, err)
		require.Empty(t, res.Metadata.DataVersion, "未登记版本保持空串，不拼内容指纹")
		require.NotEmpty(t, res.Hash)
		require.NotZero(t, h.bars.calls, "缺版本不阻断取数")
	})
}

func TestResolve_ValidatesRequestBeforeAnyIO(t *testing.T) {
	h := newHarness(t)
	req := baseRequest()
	req.From = time.Time{}

	_, err := h.agg.Resolve(context.Background(), req)
	require.ErrorIs(t, err, ErrMissingParameter)
	require.Zero(t, h.uni.calls)
	require.Zero(t, h.cal.calls)
	require.Zero(t, h.ver.calls)
	require.Zero(t, h.bars.calls)
}

func TestResolve_DeterministicBytesRegardlessOfSourceOrder(t *testing.T) {
	ordered := []market.OHLCV{
		dailyBar("600000.SH", utcDay(2026, 10, 22), 10),
		dailyBar("600000.SH", utcDay(2026, 10, 23), 11),
		dailyBar("600001.SH", utcDay(2026, 10, 22), 20),
	}
	shuffled := []market.OHLCV{ordered[2], ordered[1], ordered[0]}

	h1 := newHarness(t)
	h1.uni.symbols = []string{"600000.SH", "600001.SH"}
	h1.bars.bars = ordered
	h2 := newHarness(t)
	h2.uni.symbols = []string{"600000.SH", "600001.SH"}
	h2.bars.bars = shuffled

	first, err := h1.agg.Resolve(context.Background(), baseRequest())
	require.NoError(t, err)
	second, err := h2.agg.Resolve(context.Background(), baseRequest())
	require.NoError(t, err)
	require.Equal(t, first.Hash, second.Hash)

	ds1, err := h1.agg.Snapshot(first.Hash)
	require.NoError(t, err)
	ds2, err := h2.agg.Snapshot(second.Hash)
	require.NoError(t, err)
	require.Equal(t, ds1.Digest, ds2.Digest, "乱序输入必须产出逐字节相同的内容")
	require.Equal(t, ds1, ds2)

	for i := 1; i < len(ds1.Bars["600000.SH"]); i++ {
		require.True(t, ds1.Bars["600000.SH"][i-1].Date.Before(ds1.Bars["600000.SH"][i].Date),
			"物化后的序列必须按时间升序")
	}
}

func TestResolve_PropagatesPortErrors(t *testing.T) {
	sentinel := errors.New("upstream down")

	h := newHarness(t)
	h.uni.err = sentinel
	_, err := h.agg.Resolve(context.Background(), baseRequest())
	require.ErrorIs(t, err, sentinel)

	h = newHarness(t)
	h.cal.err = sentinel
	_, err = h.agg.Resolve(context.Background(), baseRequest())
	require.ErrorIs(t, err, sentinel)

	h = newHarness(t)
	h.ver.err = sentinel
	_, err = h.agg.Resolve(context.Background(), baseRequest())
	require.ErrorIs(t, err, sentinel)

	h = newHarness(t)
	h.bars.err = sentinel
	_, err = h.agg.Resolve(context.Background(), baseRequest())
	require.ErrorIs(t, err, sentinel)
}

// ─── Snapshot / 装配 ──────────────────────────────────────────

func TestSnapshot_RoundTripAndNotFound(t *testing.T) {
	h := newHarness(t)
	res, err := h.agg.Resolve(context.Background(), baseRequest())
	require.NoError(t, err)

	ds, err := h.agg.Snapshot(res.Hash)
	require.NoError(t, err)
	require.Equal(t, res.Hash, ds.Hash)
	require.Equal(t, res.Metadata, ds.Metadata)
	require.Len(t, ds.Bars["600000.SH"], 1)
	require.NotEmpty(t, ds.Digest)

	_, err = h.agg.Snapshot("deadbeef")
	require.ErrorIs(t, err, ErrSnapshotNotFound)

	for _, blank := range []string{"", "   "} {
		_, err = h.agg.Snapshot(blank)
		require.ErrorIs(t, err, ErrMissingParameter)
	}
}

func TestNew_RequiresEveryPort(t *testing.T) {
	cases := map[string]Options{
		"bars nil":     {Universe: &fakeUniverse{}, Calendar: &fakeCalendar{}, Versions: &fakeVersion{}},
		"universe nil": {Bars: &fakeBars{}, Calendar: &fakeCalendar{}, Versions: &fakeVersion{}},
		"calendar nil": {Bars: &fakeBars{}, Universe: &fakeUniverse{}, Versions: &fakeVersion{}},
		"versions nil": {Bars: &fakeBars{}, Universe: &fakeUniverse{}, Calendar: &fakeCalendar{}},
	}
	for name, opts := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := New(opts)
			require.ErrorIs(t, err, ErrInvalidParameter)
		})
	}

	agg, err := New(Options{Bars: &fakeBars{}, Universe: &fakeUniverse{}, Calendar: &fakeCalendar{}, Versions: &fakeVersion{}})
	require.NoError(t, err)
	require.NotNil(t, agg.cache, "未注入 Cache 时必须自建空缓存")
}

func TestSourceFrequency(t *testing.T) {
	require.Equal(t, market.Freq1m, sourceFrequency(market.Freq15m), "15m 读 1m 再聚合，不物化")
	require.Equal(t, market.Freq1d, sourceFrequency(market.Freq1d), "日线直接读日线表，不从分钟合成")
	require.Equal(t, market.Freq1m, sourceFrequency(market.Freq1m))
}
