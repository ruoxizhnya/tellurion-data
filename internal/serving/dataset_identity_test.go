package serving

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/ruoxizhnya/tellurion-contracts/domain/market"
	contracts "github.com/ruoxizhnya/tellurion-contracts/engine"
	"github.com/stretchr/testify/require"

	"tellurion-data/internal/evidence"
	"tellurion-data/internal/lake"
)

// identityMetadata 返回一份六分量齐备、回显自洽的 metadata。
func identityMetadata(calendar []time.Time) Metadata {
	universe := []string{"600000.SH", "600001.SH"}
	return Metadata{
		Universe:        universe,
		UniverseHash:    contracts.UniverseHash(universe),
		WindowStart:     calendar[0],
		WindowEnd:       calendar[len(calendar)-1],
		Frequency:       "1d",
		DataVersion:     "1d:2026-10-23+n=2#c=0011223344556677",
		CalendarHash:    contracts.CalendarHash(calendar),
		AdjustmentBasis: "qfq",
		AsOf:            utcDay(2026, 10, 24),
	}
}

// lakeRowsOfState 把一批 bar 折成湖行（与 `internal/lake.Row` 同列集）。
//
// 这里刻意在**测试**里做投影：D-03 不引入导出/转换的production代码（那归 D-04），
// 两态比对只需要「同一批内容交给 D-01 的湖求内容地址」。
func lakeRowsOfState(bars []market.OHLCV) []lake.Row {
	rows := make([]lake.Row, 0, len(bars))
	for _, b := range bars {
		row := lake.Row{
			Symbol:            b.Symbol,
			TradeDate:         b.Date.UTC().Format("2006-01-02"),
			Open:              b.Open,
			High:              b.High,
			Low:               b.Low,
			Close:             b.Close,
			Volume:            b.Volume,
			VisibleAtUnixNano: b.VisibleAt.UnixNano(),
		}
		// 可空列：nil 原样保留（缺 ≠ 0），非 nil 另存一份。
		if b.Turnover != nil {
			v := *b.Turnover
			row.Turnover = &v
		}
		if b.TradeDays != nil {
			v := int64(*b.TradeDays)
			row.TradeDays = &v
		}
		rows = append(rows, row)
	}
	return rows
}

func TestDatasetIdentity(t *testing.T) {
	calendar := []time.Time{utcDay(2026, 10, 22), utcDay(2026, 10, 23)}
	meta := identityMetadata(calendar)
	sampling := IdentitySampling{Rows: 4, Symbols: 2, Digest: "deadbeefdeadbeef"}

	base, err := meta.Identity(calendar, sampling)
	require.NoError(t, err)
	require.Len(t, base.Hash, 64)
	require.Equal(t, meta.DataVersion, base.DataVersion)

	t.Run("同一 metadata 两次派生同 hash", func(t *testing.T) {
		again, err := meta.Identity(calendar, sampling)
		require.NoError(t, err)
		require.Equal(t, base, again, "身份必须是纯函数：同输入同结果")
		require.Equal(t, contracts.DatasetSnapshotInput{
			Universe:        meta.Universe,
			Window:          contracts.DateRange{Start: meta.WindowStart, End: meta.WindowEnd},
			Frequency:       meta.Frequency,
			DataVersion:     meta.DataVersion,
			Calendar:        calendar,
			AdjustmentBasis: meta.AdjustmentBasis,
		}.Hash(), base.Hash, "身份 hash 只能来自 contracts 的唯一定义")
	})

	t.Run("改 adjustment_basis → hash 变", func(t *testing.T) {
		changed := meta
		changed.AdjustmentBasis = "hfq"
		got, err := changed.Identity(calendar, sampling)
		require.NoError(t, err)
		require.NotEqual(t, base.Hash, got.Hash)
	})

	t.Run("改 data_version → hash 变", func(t *testing.T) {
		changed := meta
		changed.DataVersion = "1d:2026-10-23+n=3#c=0011223344556678"
		got, err := changed.Identity(calendar, sampling)
		require.NoError(t, err)
		require.NotEqual(t, base.Hash, got.Hash)
	})

	t.Run("calendar_hash 变了 hash 必须变", func(t *testing.T) {
		// 回显字段不能单独改：`validateEcho` 会拦成 ErrSnapshotMismatch。
		// 真正让 calendar_hash 变的路径是「日历换了」，一并换回显。
		otherCalendar := []time.Time{utcDay(2026, 10, 22), utcDay(2026, 10, 26)}
		changed := identityMetadata(otherCalendar)
		got, err := changed.Identity(otherCalendar, sampling)
		require.NoError(t, err)
		require.NotEqual(t, base.Components.CalendarHash, got.Components.CalendarHash)
		require.NotEqual(t, base.Hash, got.Hash)
	})

	t.Run("改 as_of → hash 不变", func(t *testing.T) {
		// DATA-V2-SNAPSHOT-ASOF-NOT-IDENTITY：as_of 是求值坐标、不在冻结六分量里。
		changed := meta
		changed.AsOf = meta.AsOf.Add(48 * time.Hour)
		got, err := changed.Identity(calendar, sampling)
		require.NoError(t, err)
		require.Equal(t, base.Hash, got.Hash)
		require.Equal(t, base.Sampling, got.Sampling, "采样口径不参与 hash")
	})

	t.Run("缺 data_version → 显式错误而非空 hash", func(t *testing.T) {
		changed := meta
		changed.DataVersion = ""
		got, err := changed.Identity(calendar, sampling)
		require.ErrorIs(t, err, ErrIdentityMissing)
		require.Empty(t, got.Hash, "身份缺失不得返回零值 hash 顶替")
	})

	t.Run("identityOrAbsent 只吞身份缺失", func(t *testing.T) {
		unregistered := meta
		unregistered.DataVersion = ""
		identity, err := identityOrAbsent(unregistered, calendar, sampling)
		require.NoError(t, err)
		require.Nil(t, identity, "未登记版本是「未登记」，不是失败，也不携带身份")

		// 回显与日历漂移是另一类失败：不许被当成「未登记」吞掉。
		drifted := []time.Time{utcDay(2026, 10, 22), utcDay(2026, 10, 25)}
		_, err = identityOrAbsent(meta, drifted, sampling)
		require.ErrorIs(t, err, ErrSnapshotMismatch)
	})
}

func TestIdentity(t *testing.T) {
	calendar := []time.Time{utcDay(2026, 10, 22), utcDay(2026, 10, 23)}
	meta := identityMetadata(calendar)
	sampling := IdentitySampling{Rows: 4, Symbols: 2, Digest: "a1b2c3d4e5f60718"}
	id, err := meta.Identity(calendar, sampling)
	require.NoError(t, err)

	t.Run("六分量齐备：缺任一即构造失败", func(t *testing.T) {
		cases := []struct {
			name   string
			mutate func(*Metadata)
		}{
			{"universe", func(m *Metadata) { m.Universe = nil }},
			{"window_start", func(m *Metadata) { m.WindowStart = time.Time{} }},
			{"window_end", func(m *Metadata) { m.WindowEnd = time.Time{} }},
			{"frequency", func(m *Metadata) { m.Frequency = "" }},
			{"data_version", func(m *Metadata) { m.DataVersion = "" }},
			{"calendar_hash", func(m *Metadata) { m.CalendarHash = "" }},
			{"adjustment_basis", func(m *Metadata) { m.AdjustmentBasis = "" }},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				broken := meta
				tc.mutate(&broken)
				got, err := broken.Identity(calendar, sampling)
				require.ErrorIs(t, err, ErrIdentityMissing)
				require.Empty(t, got.Hash)
			})
		}
	})

	t.Run("与 evidence.CanonicalHash 对同一 payload 取值一致", func(t *testing.T) {
		payload, err := id.IdentityPayload()
		require.NoError(t, err)
		want, err := evidence.CanonicalHash(payload)
		require.NoError(t, err)
		require.Len(t, want, 64)

		// 同一 payload 用另一种键序重建：canonical 化后必须同值。
		// （两份 hash 口径不同：`Hash` 是 contracts 的域标签编码，
		// `evidence.CanonicalHash` 是证据归档口径 —— 这里只比对后者。）
		alt, err := json.Marshal(map[string]any{
			"dataset_snapshot_hash": id.Hash,
			"universe":              id.Components.Universe,
			"universe_hash":         id.Components.UniverseHash,
			"window_start":          id.Components.WindowStart.UTC().Format(time.RFC3339Nano),
			"window_end":            id.Components.WindowEnd.UTC().Format(time.RFC3339Nano),
			"frequency":             id.Components.Frequency,
			"data_version":          id.Components.DataVersion,
			"calendar_hash":         id.Components.CalendarHash,
			"adjustment_basis":      id.Components.AdjustmentBasis,
			"rows":                  int64(4),
			"symbols":               2,
			"content_digest":        "a1b2c3d4e5f60718",
		})
		require.NoError(t, err)
		got, err := evidence.CanonicalHash(alt)
		require.NoError(t, err)
		require.Equal(t, want, got)

		// 改一个分量 ⇒ 归档指纹必须变。
		changed := id
		changed.Components.AdjustmentBasis = "hfq"
		changedPayload, err := changed.IdentityPayload()
		require.NoError(t, err)
		changedHash, err := evidence.CanonicalHash(changedPayload)
		require.NoError(t, err)
		require.NotEqual(t, want, changedHash)
		t.Logf("E-V21-1 身份：hash=%s evidence=%s（改 adjustment_basis 后 %s）", id.Hash, want, changedHash)
	})
}

// TestDatasetIdentityTwoStates 钉住「两态同 hash」：同一批内容在两处独立物化
// （研发湖 / 生产态导出），湖侧内容地址与六分量身份必须同时相等。
//
// 宽表腿（真 TimescaleDB）由 D-22 在 W1-02 容器上取证，不在本条单测里冒充。
func TestDatasetIdentityTwoStates(t *testing.T) {
	calendar := []time.Time{utcDay(2026, 10, 22), utcDay(2026, 10, 23)}
	bars := []market.OHLCV{
		dailyBar("600000.SH", calendar[0], 10),
		dailyBar("600000.SH", calendar[1], 11),
		dailyBar("600001.SH", calendar[0], 20),
		dailyBar("600001.SH", calendar[1], 21),
	}
	meta := identityMetadata(calendar)
	identity, err := meta.Identity(calendar, IdentitySampling{Rows: 4, Symbols: 2, Digest: "feedfacefeedface"})
	require.NoError(t, err)

	snapshot := lake.Snapshot{
		SchemaVersion: lake.SchemaVersion,
		Dataset:       "market.ohlcv_daily_qfq",
		Rows:          lakeRowsOfState(bars),
	}
	root := t.TempDir()
	manA, err := lake.NewWriter(filepath.Join(root, "lake")).Write(snapshot)
	require.NoError(t, err)
	// 第二态：另一处独立物化后再经湖读面读回（读面会复算内容 hash）。
	manB, err := lake.NewWriter(filepath.Join(root, "wide")).Write(snapshot)
	require.NoError(t, err)
	read, err := lake.ReadHeap(lake.ManifestPath(filepath.Join(root, "wide"), manB.Partition, manB.ContentHash))
	require.NoError(t, err)

	idA, err := identity.WithLakeContent(manA)
	require.NoError(t, err)
	idB, err := identity.WithLakeContent(read.Manifest)
	require.NoError(t, err)

	require.Equal(t, idA.Hash, idB.Hash)
	require.Equal(t, idA.LakeContentHash, idB.LakeContentHash)
	require.NoError(t, idA.SameSnapshotAs(idB))
	t.Logf("E-V04-4 两态：identity=%s lake_content_a=%s lake_content_b=%s rows=%d",
		idA.Hash, idA.LakeContentHash, idB.LakeContentHash, manA.RowCount)

	t.Run("内容改一行 → 两态不一致", func(t *testing.T) {
		tampered := lakeRowsOfState(bars)
		tampered[0].Volume += 1
		manC, err := lake.NewWriter(filepath.Join(root, "tampered")).Write(lake.Snapshot{
			SchemaVersion: lake.SchemaVersion,
			Dataset:       "market.ohlcv_daily_qfq",
			Rows:          tampered,
		})
		require.NoError(t, err)
		idC, err := identity.WithLakeContent(manC)
		require.NoError(t, err)
		require.NotEqual(t, idA.LakeContentHash, idC.LakeContentHash)
		require.ErrorIs(t, idA.SameSnapshotAs(idC), ErrIdentityMismatch)
		t.Logf("E-V04-4 改一行后：lake_content_c=%s（与 a/b 不等）", idC.LakeContentHash)
	})

	t.Run("缺湖侧内容地址 → 不可比，不许当成一致", func(t *testing.T) {
		require.ErrorIs(t, identity.SameSnapshotAs(idA), ErrIdentityIncomparable)
		require.ErrorIs(t, DatasetIdentity{}.SameSnapshotAs(idA), ErrIdentityMissing)
	})

	t.Run("湖侧不可比即拒绝封身份", func(t *testing.T) {
		wrongRows := identity
		wrongRows.Sampling.Rows = 5
		_, err := wrongRows.WithLakeContent(manA)
		require.ErrorIs(t, err, ErrIdentityMismatch)

		narrowCalendar := []time.Time{calendar[1]}
		narrow := identityMetadata(narrowCalendar)
		narrowID, err := narrow.Identity(narrowCalendar, IdentitySampling{Rows: 4, Symbols: 2})
		require.NoError(t, err)
		_, err = narrowID.WithLakeContent(manA)
		require.ErrorIs(t, err, ErrIdentityMismatch, "湖分区越出身份窗口 ⇒ 不是同一份快照")
	})
}
