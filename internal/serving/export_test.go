package serving

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math"
	"testing"
	"time"

	"github.com/ruoxizhnya/tellurion-contracts/domain/market"
	contracts "github.com/ruoxizhnya/tellurion-contracts/engine"
	"github.com/stretchr/testify/require"
)

// DATA-V2-READONLY-SNAPSHOT-EXPORT：导出包 = 一次 resolve 的持久化，
// 身份复用六分量 + `as_of`，每行带 `visible_at`；未来行一律失败（不静默丢弃）。

func exportFixture(t *testing.T, asOf time.Time, version string, bars map[string][]market.OHLCV) Dataset {
	t.Helper()
	universe := make([]string, 0, len(bars))
	for symbol := range bars {
		universe = append(universe, symbol)
	}
	// 夹具的 universe 顺序必须与 metadata 一致（排序后），否则回显校验会红。
	symbols, err := normalizeSymbols(universe)
	require.NoError(t, err)
	calendar := []time.Time{utcDay(2026, 10, 22), utcDay(2026, 10, 23)}
	meta := Metadata{
		Universe:        symbols,
		UniverseHash:    contracts.UniverseHash(symbols),
		WindowStart:     utcDay(2026, 10, 22),
		WindowEnd:       utcDay(2026, 10, 23),
		Frequency:       "1d",
		DataVersion:     version,
		CalendarHash:    contracts.CalendarHash(calendar),
		AdjustmentBasis: "qfq",
		AsOf:            asOf,
	}
	return Dataset{Hash: meta.snapshotInput(calendar).Hash(), Metadata: meta, Bars: bars}
}

func visibleBars() map[string][]market.OHLCV {
	return map[string][]market.OHLCV{
		"600000.SH": {dailyBar("600000.SH", utcDay(2026, 10, 22), 10)},
	}
}

func TestBuildExport_CarriesIdentityAndPITRows(t *testing.T) {
	ds := exportFixture(t, utcDay(2026, 10, 24), "1d:2026-10-23+n=2#c=0123456789abcdef", visibleBars())

	got, err := BuildExport(ds, "")
	require.NoError(t, err)
	require.Equal(t, ds.Hash, got.Package.DatasetHash)
	require.True(t, got.Package.AsOf.Equal(ds.Metadata.AsOf))
	require.Equal(t, "json", got.Package.Format)
	require.True(t, got.Package.DataVersionRegistered, "登记形状的版本必须标 registered")
	require.NotEmpty(t, got.Package.ExportID)

	var round ExportPackage
	require.NoError(t, json.Unmarshal(got.Bundle, &round))
	roundTrip, err := json.Marshal(round)
	require.NoError(t, err)
	require.Equal(t, got.Bundle, roundTrip, "bundle 必须能被逐字段读回（时间按瞬时比较，不比时区名）")

	// 六项身份 + as_of 都在包里。
	require.Equal(t, ds.Metadata.UniverseHash, round.Metadata.UniverseHash)
	require.True(t, round.Metadata.WindowStart.Equal(ds.Metadata.WindowStart))
	require.True(t, round.Metadata.WindowEnd.Equal(ds.Metadata.WindowEnd))
	require.Equal(t, ds.Metadata.Frequency, round.Metadata.Frequency)
	require.Equal(t, ds.Metadata.DataVersion, round.Metadata.DataVersion)
	require.Equal(t, ds.Metadata.CalendarHash, round.Metadata.CalendarHash)
	require.Equal(t, ds.Metadata.AdjustmentBasis, round.Metadata.AdjustmentBasis)
	require.True(t, round.AsOf.Equal(ds.Metadata.AsOf))

	// 每行都带 visible_at（导出即 PIT）。
	require.NotEmpty(t, round.Bars)
	for _, series := range round.Bars {
		for _, bar := range series {
			require.False(t, bar.VisibleAt.IsZero(), "导出包每行必须带 visible_at")
			require.False(t, bar.VisibleAt.After(round.AsOf))
		}
	}

	sum := sha256.Sum256(got.Bundle)
	require.Equal(t, hex.EncodeToString(sum[:]), got.Digest)
}

func TestBuildExport_RejectsFutureRow(t *testing.T) {
	asOf := utcDay(2026, 10, 24)
	future := dailyBar("600000.SH", utcDay(2026, 10, 25), 11)
	ds := exportFixture(t, asOf, "1d:2026-10-23+n=2#c=0123456789abcdef",
		map[string][]market.OHLCV{"600000.SH": {future}})

	_, err := BuildExport(ds, "json")
	require.ErrorIs(t, err, ErrExportPITViolation, "visible_at > as_of 必须导出失败，不静默丢弃")
	require.Contains(t, err.Error(), "600000.SH")
	require.Contains(t, err.Error(), "2026-10-25")
}

func TestBuildExport_RejectsMissingVisibleAt(t *testing.T) {
	bar := dailyBar("600000.SH", utcDay(2026, 10, 22), 10)
	bar.VisibleAt = time.Time{}
	ds := exportFixture(t, utcDay(2026, 10, 24), "1d:2026-10-23+n=2#c=0123456789abcdef",
		map[string][]market.OHLCV{"600000.SH": {bar}})

	_, err := BuildExport(ds, "json")
	require.ErrorIs(t, err, ErrExportPITViolation, "缺 visible_at 的行不可证明 PIT，导出失败")
}

func TestBuildExport_RejectsZeroAsOf(t *testing.T) {
	ds := exportFixture(t, time.Time{}, "1d:2026-10-23+n=2#c=0123456789abcdef", visibleBars())
	_, err := BuildExport(ds, "json")
	require.ErrorIs(t, err, ErrInvalidParameter)
}

// NaN 价格不可编码（json.Marshal 会拒），导出必须带上下文失败而不是回半包。
func TestBuildExport_UnencodableBarsFailsLoudly(t *testing.T) {
	bars := visibleBars()
	bar := bars["600000.SH"][0]
	bar.Close = math.NaN()
	bars["600000.SH"][0] = bar
	ds := exportFixture(t, utcDay(2026, 10, 24), "1d:2026-10-23+n=2#c=0123456789abcdef", bars)

	_, err := BuildExport(ds, "json")
	require.Error(t, err)
	require.Contains(t, err.Error(), "encode export")
}

func TestBuildExport_UnknownFormat(t *testing.T) {
	ds := exportFixture(t, utcDay(2026, 10, 24), "1d:2026-10-23+n=2#c=0123456789abcdef", visibleBars())
	_, err := BuildExport(ds, "csv")
	require.ErrorIs(t, err, ErrInvalidParameter)
	require.Contains(t, err.Error(), "csv")

	got, err := BuildExport(ds, " JSON ")
	require.NoError(t, err)
	require.Equal(t, "json", got.Package.Format)
}

// 不可变：内容相同命中同一 export_id；不同 as_of 就是不同包（ADR-042 D6/D10）。
func TestBuildExport_IdIsDerivedFromHashAsOfAndFormat(t *testing.T) {
	asOf := utcDay(2026, 10, 24)
	first, err := BuildExport(exportFixture(t, asOf, "1d:2026-10-23+n=2#c=0123456789abcdef", visibleBars()), "json")
	require.NoError(t, err)
	again, err := BuildExport(exportFixture(t, asOf, "1d:2026-10-23+n=2#c=0123456789abcdef", visibleBars()), "json")
	require.NoError(t, err)
	require.Equal(t, first.Package.ExportID, again.Package.ExportID)
	require.Equal(t, first.Digest, again.Digest, "同请求两次必须同字节")

	later, err := BuildExport(exportFixture(t, asOf.AddDate(0, 0, 1), "1d:2026-10-23+n=2#c=0123456789abcdef", visibleBars()), "json")
	require.NoError(t, err)
	require.NotEqual(t, first.Package.ExportID, later.Package.ExportID, "不同 as_of 是另一份包")
}

func TestBuildExport_UnregisteredVersionLabeled(t *testing.T) {
	registered := exportFixture(t, utcDay(2026, 10, 24), "1d:2026-10-23+n=2#c=0123456789abcdef", visibleBars())
	got, err := BuildExport(registered, "json")
	require.NoError(t, err)
	require.True(t, got.Package.DataVersionRegistered)

	legacy := exportFixture(t, utcDay(2026, 10, 24), "tushare-2026.01", visibleBars())
	got, err = BuildExport(legacy, "json")
	require.NoError(t, err)
	require.False(t, got.Package.DataVersionRegistered,
		"未登记版本必须显式标注，禁止据此做重放一致性判定（ADR-042 D7）")
}

func TestBuildExport_SortsSymbolsForStableBytes(t *testing.T) {
	bars := map[string][]market.OHLCV{
		"600001.SH": {dailyBar("600001.SH", utcDay(2026, 10, 22), 20)},
		"600000.SH": {dailyBar("600000.SH", utcDay(2026, 10, 22), 10)},
	}
	ds := exportFixture(t, utcDay(2026, 10, 24), "1d:2026-10-23+n=2#c=0123456789abcdef", bars)
	got, err := BuildExport(ds, "json")
	require.NoError(t, err)

	var round ExportPackage
	require.NoError(t, json.Unmarshal(got.Bundle, &round))
	require.Len(t, round.Bars, 2)
}

// ─── 研究区对象存储（内存实现，测试与本机）────────────────────

func TestMemoryExportStore_IsImmutableAndIdempotent(t *testing.T) {
	store := NewMemoryExportStore()
	created := utcDay(2026, 10, 24)

	require.NoError(t, store.Put("id-1", []byte("body"), created))
	require.NoError(t, store.Put("id-1", []byte("body"), created), "同内容重复落是幂等命中")
	require.ErrorIs(t, store.Put("id-1", []byte("other"), created), ErrExportConflict,
		"同 export_id 不同字节必须响亮失败，不覆盖")

	got, ok := store.Get("id-1")
	require.True(t, ok)
	require.Equal(t, "body", string(got))
	_, ok = store.Get("missing")
	require.False(t, ok)
}

func TestMemoryExportStore_ReapsUnreferencedAfterTTL(t *testing.T) {
	store := NewMemoryExportStore()
	created := utcDay(2026, 10, 24)
	require.NoError(t, store.Put("old-unreferenced", []byte("a"), created))
	require.NoError(t, store.Put("old-referenced", []byte("b"), created))
	require.NoError(t, store.Put("fresh", []byte("c"), created.AddDate(0, 0, 6)))
	store.MarkReferenced("old-referenced")

	// 不依赖真实等待：用注入的 now 算截止时间（`--as-of` 口径）。
	reaped := store.Reap(ExportRetentionCutoff(created.AddDate(0, 0, 8)))
	require.Equal(t, 1, reaped, "7 天后只回收未被引用的对象")

	_, ok := store.Get("old-unreferenced")
	require.False(t, ok)
	_, ok = store.Get("old-referenced")
	require.True(t, ok, "被引用的对象随引用 run 的保留期，不由本清理器回收")
	_, ok = store.Get("fresh")
	require.True(t, ok, "未满 7 天不回收")
}

func TestExportRetentionCutoff(t *testing.T) {
	now := utcDay(2026, 11, 30)
	require.Equal(t, 7*24*time.Hour, ExportTTL)
	require.True(t, ExportRetentionCutoff(now).Equal(now.Add(-ExportTTL)))
}
