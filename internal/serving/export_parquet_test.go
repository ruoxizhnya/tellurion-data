package serving

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ruoxizhnya/tellurion-contracts/domain/market"
	"github.com/stretchr/testify/require"

	"tellurion-data/internal/lake"
)

// DATA-V2-W1-PARQUET-EXPORT：导出扩成 JSON + Parquet 双向（`I-V04.P5` / `I-V21.P2`）。
//
// 三条判据（派单 D-04）：Parquet 导出后由 lake 读回行/字段与源一致；`export_id`
// 与 json 版不同且二次导出一致；导出 → 导入 hash 相同、反向（研发 → 生产）被拒且
// 零写入、两侧 hash 不一致时阻断且不产出。

// dirState 是一个目录树里的文件数与总字节数（零写入的判据）。
type dirState struct {
	files int
	bytes int64
}

func snapshotDirState(t *testing.T, root string) dirState {
	t.Helper()
	var state dirState
	err := filepath.WalkDir(root, func(_ string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		state.files++
		state.bytes += info.Size()
		return nil
	})
	require.NoError(t, err)
	return state
}

func readDirNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

// parquetFixture 返回一份日频、六分量齐备的两票两日快照。
func parquetFixture(t *testing.T) (Dataset, []time.Time) {
	t.Helper()
	calendar := []time.Time{utcDay(2026, 10, 22), utcDay(2026, 10, 23)}
	bars := map[string][]market.OHLCV{
		"600000.SH": {
			dailyBar("600000.SH", calendar[0], 10),
			dailyBar("600000.SH", calendar[1], 11),
		},
		"600001.SH": {
			dailyBar("600001.SH", calendar[0], 20),
			dailyBar("600001.SH", calendar[1], 21),
		},
	}
	ds := exportFixture(t, utcDay(2026, 10, 24), "1d:2026-10-23+n=2#c=0123456789abcdef", bars)
	return ds, calendar
}

// requireSameBars 逐字段比较两组 bars（时间按瞬时比，不比起时区名）。
func requireSameBars(t *testing.T, want, got map[string][]market.OHLCV) {
	t.Helper()
	require.Len(t, got, len(want))
	for symbol, wantSeries := range want {
		gotSeries, ok := got[symbol]
		require.True(t, ok, "%s 必须读回", symbol)
		require.Len(t, gotSeries, len(wantSeries), symbol)
		for i := range wantSeries {
			w, g := wantSeries[i], gotSeries[i]
			require.Equal(t, w.Symbol, g.Symbol)
			require.True(t, w.Date.Equal(g.Date), "%s[%d] date", symbol, i)
			for _, field := range []struct {
				name string
				want float64
				got  float64
			}{
				{"open", w.Open, g.Open},
				{"high", w.High, g.High},
				{"low", w.Low, g.Low},
				{"close", w.Close, g.Close},
				{"volume", w.Volume, g.Volume},
			} {
				require.Equal(t, math.Float64bits(field.want), math.Float64bits(field.got),
					"%s[%d] %s 必须逐位相等", symbol, i, field.name)
			}
			// 可空两列：nil 与 0 必须各自原样读回（湖里也不许把缺折成 0）。
			require.Equal(t, w.Turnover == nil, g.Turnover == nil, "%s[%d] turnover 的「有没有值」必须一致", symbol, i)
			if w.Turnover != nil {
				require.Equal(t, math.Float64bits(*w.Turnover), math.Float64bits(*g.Turnover),
					"%s[%d] turnover 必须逐位相等", symbol, i)
			}
			require.Equal(t, w.TradeDays == nil, g.TradeDays == nil, "%s[%d] trade_days 的「有没有值」必须一致", symbol, i)
			if w.TradeDays != nil {
				require.Equal(t, *w.TradeDays, *g.TradeDays, "%s[%d] trade_days", symbol, i)
			}
			require.Equal(t, w.Frequency, g.Frequency, "%s[%d] frequency", symbol, i)
			require.True(t, w.VisibleAt.Equal(g.VisibleAt), "%s[%d] visible_at", symbol, i)
		}
	}
}

// TestExportParquetKeepsMissingTurnover 钉住导出腿的缺失语义（`DATA-OHLCV-NULLABLE-FIELDS`）：
// 缺成交额 / 缺交易日数的行**能被导出**（缺是合法源端行为，不是坏行），落湖后读回仍是
// `nil` 而不是 0。反证：`lakeRowsForExport` 把 nil 折成 0 ⇒ 本用例红。
func TestExportParquetKeepsMissingTurnover(t *testing.T) {
	bar := dailyBar("600000.SH", utcDay(2026, 10, 22), 10)
	bar.Turnover = nil
	bar.TradeDays = nil
	ds := exportFixture(t, utcDay(2026, 10, 24), "1d:2026-10-23+n=1#c=0123456789abcdef",
		map[string][]market.OHLCV{"600000.SH": {bar}})

	root := t.TempDir()
	exported, err := BuildExport(ds, exportFormatParquet, WithLakeRoot(root), WithExportStagingParent(t.TempDir()))
	require.NoError(t, err, "缺成交额是合法源端行为，不许让整条导出失败")

	read, err := lake.ReadHeap(lake.ManifestPath(root, exported.Package.Lake.Partition, exported.Package.Lake.ContentHash))
	require.NoError(t, err)
	require.Len(t, read.Rows, 1)
	require.Nil(t, read.Rows[0].Turnover, "缺成交额必须写成 NULL，不许折 0")
	require.Nil(t, read.Rows[0].TradeDays, "缺交易日数必须写成 NULL，不许折 0")

	gotBars, _, err := projectLakeRows(read.Rows, exportDailyFrequency)
	require.NoError(t, err)
	require.Len(t, gotBars["600000.SH"], 1)
	require.Nil(t, gotBars["600000.SH"][0].Turnover, "读回仍是 nil（不是 0）")
	require.Nil(t, gotBars["600000.SH"][0].TradeDays)
}

func TestExportParquet(t *testing.T) {
	ds, _ := parquetFixture(t)
	root := t.TempDir()
	staging := t.TempDir()

	exported, err := BuildExport(ds, exportFormatParquet, WithLakeRoot(root), WithExportStagingParent(staging))
	require.NoError(t, err)
	require.Equal(t, exportFormatParquet, exported.Package.Format)
	require.NotNil(t, exported.Package.Lake)
	require.Empty(t, readDirNames(t, staging), "预检临时目录必须零残留（成功路径）")

	ref := exported.Package.Lake
	read, err := lake.ReadHeap(lake.ManifestPath(root, ref.Partition, ref.ContentHash))
	require.NoError(t, err, "写出的 Parquet 必须能被湖读面读回（读面会复算内容 hash）")
	require.Equal(t, ref.RowCount, int64(len(read.Rows)))
	require.Equal(t, ref.ContentHash, read.Manifest.ContentHash)

	gotBars, gotDigest, err := projectLakeRows(read.Rows, exportDailyFrequency)
	require.NoError(t, err)
	require.Equal(t, ref.ContentDigest, gotDigest, "导出前后内容指纹必须一致")
	requireSameBars(t, ds.Bars, gotBars)

	for _, series := range gotBars {
		for _, bar := range series {
			require.False(t, bar.VisibleAt.IsZero(), "Parquet 行必须带 visible_at")
			require.True(t, bar.VisibleAt.Equal(bar.VisibleAt.UTC()))
		}
	}
	t.Logf("E-V04-1 Parquet 导出：export_id=%s partition=%s/%s..%s rows=%d bytes=%d lake_content=%s digest=%s",
		exported.Package.ExportID, ref.Partition.Dataset, ref.Partition.From, ref.Partition.To,
		ref.RowCount, ref.DataBytes, ref.ContentHash, ref.ContentDigest)

	t.Run("export_id 进格式：parquet 与 json 不同，二次 parquet 一致", func(t *testing.T) {
		asJSON, err := BuildExport(ds, exportFormatJSON)
		require.NoError(t, err)
		require.NotEqual(t, asJSON.Package.ExportID, exported.Package.ExportID,
			"格式进 id：同一快照的两种格式不得共用存储坐标")
		t.Logf("E-V04-1 存储坐标：json=%s parquet=%s（同一 dataset_hash）",
			asJSON.Package.ExportID, exported.Package.ExportID)

		again, err := BuildExport(ds, exportFormatParquet, WithLakeRoot(root), WithExportStagingParent(staging))
		require.NoError(t, err)
		require.Equal(t, exported.Package.ExportID, again.Package.ExportID)
		require.Equal(t, ref.ContentHash, again.Package.Lake.ContentHash, "二次导出必须命中同一湖对象")
		require.Equal(t, 2, snapshotDirState(t, root).files, "二次导出不新增文件（数据文件 + manifest）")
		require.Empty(t, readDirNames(t, staging), "预检临时目录必须零残留")
	})

	t.Run("缺湖落点 ⇒ 参数错误且零产出", func(t *testing.T) {
		_, err := BuildExport(ds, exportFormatParquet, WithExportStagingParent(staging))
		require.ErrorIs(t, err, ErrInvalidParameter)
		require.Contains(t, err.Error(), "lake root")
		require.Empty(t, readDirNames(t, staging), "参数错误时不得留下预检目录")
	})

	t.Run("非日频 ⇒ 拒绝（湖行承载不了盘中时刻）", func(t *testing.T) {
		minute := ds
		minute.Metadata.Frequency = "1m"
		_, err := BuildExport(minute, exportFormatParquet, WithLakeRoot(t.TempDir()), WithExportStagingParent(staging))
		require.ErrorIs(t, err, ErrInvalidParameter)
		require.Contains(t, err.Error(), "1d")
		require.Empty(t, readDirNames(t, staging))
	})

	t.Run("盘中时刻的 bar ⇒ 拒绝而非静默压成同一交易日", func(t *testing.T) {
		intraday := dailyBar("600000.SH", utcDay(2026, 10, 22), 10)
		intraday.Date = intraday.Date.Add(9*time.Hour + 30*time.Minute)
		broken := exportFixture(t, utcDay(2026, 10, 24), "1d:2026-10-23+n=2#c=0123456789abcdef",
			map[string][]market.OHLCV{"600000.SH": {intraday}})
		_, err := BuildExport(broken, exportFormatParquet, WithLakeRoot(t.TempDir()), WithExportStagingParent(staging))
		require.ErrorIs(t, err, ErrInvalidParameter)
		require.Contains(t, err.Error(), "UTC 零点")
	})

	t.Run("预检失败也清理临时目录且真实根零产出", func(t *testing.T) {
		badRoot := t.TempDir()
		bar := dailyBar("600000.SH", utcDay(2026, 10, 22), 10)
		bar.Close = 0
		broken := exportFixture(t, utcDay(2026, 10, 24), "1d:2026-10-23+n=2#c=0123456789abcdef",
			map[string][]market.OHLCV{"600000.SH": {bar}})

		_, err := BuildExport(broken, exportFormatParquet, WithLakeRoot(badRoot), WithExportStagingParent(staging))
		require.ErrorIs(t, err, lake.ErrInvalidRow)
		require.Empty(t, readDirNames(t, staging), "失败路径同样必须零残留")
		require.Equal(t, dirState{}, snapshotDirState(t, badRoot), "预检失败不得在真实湖根留下文件")
	})

	t.Run("未知格式仍拒绝，json 大小写归一不变", func(t *testing.T) {
		_, err := BuildExport(ds, "csv")
		require.ErrorIs(t, err, ErrInvalidParameter)
		require.Contains(t, err.Error(), "csv")

		got, err := BuildExport(ds, " PARQUET ")
		// 缺湖落点 ⇒ 说明格式已被接受（归一到 parquet），不是格式分诊。
		require.ErrorIs(t, err, ErrInvalidParameter)
		require.Contains(t, err.Error(), "lake root")
		require.Empty(t, got.Package.ExportID)
	})
}

func TestBidirectionalExport(t *testing.T) {
	ds, calendar := parquetFixture(t)
	root := t.TempDir()
	staging := t.TempDir()

	exported, err := BuildExport(ds, exportFormatParquet, WithLakeRoot(root), WithExportStagingParent(staging))
	require.NoError(t, err)
	require.NotNil(t, exported.Package.Lake)
	ref := exported.Package.Lake
	manifestPath := lake.ManifestPath(root, ref.Partition, ref.ContentHash)

	imported, err := ImportParquet(ImportRequest{
		ManifestPath:   manifestPath,
		Metadata:       exported.Package.Metadata,
		Calendar:       calendar,
		Direction:      ExportProductionToResearch,
		ExpectedHash:   exported.Package.DatasetHash,
		ExpectedDigest: ref.ContentDigest,
	})
	require.NoError(t, err)
	require.Equal(t, ds.Hash, imported.Hash, "导出 → 导入 hash 必须相同")
	require.Equal(t, ref.ContentDigest, imported.Digest, "导出 → 导入内容指纹必须相同")
	requireSameBars(t, ds.Bars, imported.Bars)
	t.Logf("E-V21-1 Parquet 双向：export_id=%s dataset_hash=%s lake_content=%s digest=%s",
		exported.Package.ExportID, imported.Hash, ref.ContentHash, imported.Digest)

	t.Run("反向导出：拒绝且 lake 根零写入", func(t *testing.T) {
		before := snapshotDirState(t, root)
		_, err := BuildExport(ds, exportFormatParquet,
			WithLakeRoot(root), WithExportStagingParent(staging), WithDirection(ExportResearchToProduction))
		require.ErrorIs(t, err, ErrExportDirection)
		require.Contains(t, err.Error(), "禁止反写")
		require.Equal(t, before, snapshotDirState(t, root), "反向导出不得写任何文件或字节")
		require.Empty(t, readDirNames(t, staging))
	})

	t.Run("反向导入：拒绝且 lake 根零写入", func(t *testing.T) {
		before := snapshotDirState(t, root)
		blocked, err := ImportParquet(ImportRequest{
			ManifestPath: manifestPath,
			Metadata:     exported.Package.Metadata,
			Calendar:     calendar,
			Direction:    ExportResearchToProduction,
		})
		require.ErrorIs(t, err, ErrExportDirection)
		require.Contains(t, err.Error(), "禁止反写")
		require.Empty(t, blocked.Hash)
		require.Equal(t, before, snapshotDirState(t, root), "反向导入不得写任何文件或字节")
	})

	t.Run("身份不一致：阻断且不返回数据集", func(t *testing.T) {
		blocked, err := ImportParquet(ImportRequest{
			ManifestPath:   manifestPath,
			Metadata:       exported.Package.Metadata,
			Calendar:       calendar,
			Direction:      ExportProductionToResearch,
			ExpectedHash:   strings.Repeat("0", 64),
			ExpectedDigest: ref.ContentDigest,
		})
		require.ErrorIs(t, err, ErrIdentityMismatch)
		require.Empty(t, blocked.Hash, "阻断时不得返回任何数据集")
	})

	t.Run("内容指纹不一致：阻断且不返回数据集", func(t *testing.T) {
		blocked, err := ImportParquet(ImportRequest{
			ManifestPath:   manifestPath,
			Metadata:       exported.Package.Metadata,
			Calendar:       calendar,
			Direction:      ExportProductionToResearch,
			ExpectedHash:   exported.Package.DatasetHash,
			ExpectedDigest: strings.Repeat("0", 64),
		})
		require.ErrorIs(t, err, ErrIdentityMismatch)
		require.Empty(t, blocked.Hash)
	})

	t.Run("湖侧 manifest 被改：读面复算不一致即阻断", func(t *testing.T) {
		raw, err := os.ReadFile(manifestPath)
		require.NoError(t, err)
		var manifest lake.Manifest
		require.NoError(t, json.Unmarshal(raw, &manifest))
		manifest.ContentHash = strings.Repeat("0", 64)
		tampered, err := json.MarshalIndent(manifest, "", "  ")
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(manifestPath, append(tampered, '\n'), 0o644))

		blocked, err := ImportParquet(ImportRequest{
			ManifestPath: manifestPath,
			Metadata:     exported.Package.Metadata,
			Calendar:     calendar,
			Direction:    ExportProductionToResearch,
		})
		require.ErrorIs(t, err, lake.ErrHashMismatch)
		require.Empty(t, blocked.Hash, "湖侧内容地址不自洽时不得返回数据集")
	})
}
