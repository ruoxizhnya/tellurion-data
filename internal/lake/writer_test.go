package lake

import (
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parquet-go/parquet-go"
)

// TestRealFixtureIntegrity 钉住夹具本身：行数与登记值一致，且每一行都过写侧校验。
//
// 夹具是 D-01 全部证据的输入，它被静默改小或改坏会让「真实数据」的结论失真。
func TestRealFixtureIntegrity(t *testing.T) {
	rows := loadRealRows(t, 0)
	if len(rows) != realFixtureRows {
		t.Fatalf("夹具行数变了: got=%d want=%d", len(rows), realFixtureRows)
	}
	for i := range rows {
		if err := validateRow(rows[i]); err != nil {
			t.Fatalf("夹具第 %d 行过不了写侧校验: %v", i, err)
		}
	}
}

// TestParquetRoundTripKeepsMissingTurnover 钉住 schema v2 的核心承诺：
// **「缺成交额」写进湖里仍是「缺」，读回来还是 nil**，不会变成 0；
// 而显式 0 读回来仍是「非 nil 的 0」。两行的内容 hash 也因此不同。
func TestParquetRoundTripKeepsMissingTurnover(t *testing.T) {
	base := loadRealRows(t, 1)[0]
	missing := base
	missing.Symbol = "000001.SZ"
	missing.Turnover = nil
	missing.TradeDays = nil
	explicitZero := base
	explicitZero.Symbol = "600000.SH"
	explicitZero.Turnover = lakeF64Ptr(0)
	explicitZero.TradeDays = lakeI64Ptr(0)

	root := t.TempDir()
	manifest, err := NewWriter(root).Write(Snapshot{
		SchemaVersion: SchemaVersion,
		Dataset:       realDataset,
		Rows:          []Row{missing, explicitZero},
	})
	if err != nil {
		t.Fatalf("写缺成交额的快照失败（缺是合法源端行为，不是坏行）: %v", err)
	}
	read, err := ReadHeap(manifestPathOf(root, manifest))
	if err != nil {
		t.Fatalf("读回失败: %v", err)
	}
	bySymbol := map[string]Row{}
	for _, row := range read.Rows {
		bySymbol[row.Symbol] = row
	}
	gotMissing, ok := bySymbol["000001.SZ"]
	if !ok {
		t.Fatalf("缺成交额的行没有读回: %+v", read.Rows)
	}
	if gotMissing.Turnover != nil {
		t.Fatalf("缺成交额读回变成了 %v（必须仍是 nil，不许折 0）", *gotMissing.Turnover)
	}
	if gotMissing.TradeDays != nil {
		t.Fatalf("缺交易日数读回变成了 %v（必须仍是 nil）", *gotMissing.TradeDays)
	}
	gotZero, ok := bySymbol["600000.SH"]
	if !ok {
		t.Fatalf("显式 0 的行没有读回: %+v", read.Rows)
	}
	if gotZero.Turnover == nil || *gotZero.Turnover != 0 {
		t.Fatalf("显式成交额 0 必须保持为「非 nil 的 0」，得到 %v", gotZero.Turnover)
	}

	// 缺 与 0 必须是两个内容身份：把缺的那行改成显式 0，内容 hash 必须变。
	zeroed := missing
	zeroed.Turnover = lakeF64Ptr(0)
	zeroed.TradeDays = lakeI64Ptr(0)
	missingHash, err := contentHash(SchemaVersion, realDataset, []Row{missing})
	if err != nil {
		t.Fatalf("求缺失行 hash 失败: %v", err)
	}
	zeroHash, err := contentHash(SchemaVersion, realDataset, []Row{zeroed})
	if err != nil {
		t.Fatalf("求零值行 hash 失败: %v", err)
	}
	if missingHash == zeroHash {
		t.Fatalf("缺成交额与成交额 0 算出了同一个内容 hash %s（两者必须可分）", missingHash)
	}
}

// TestParquetRoundTrip 是 `E-V04-1` 的主判据：写 → 读 → 再写，内容 hash 稳定，
// manifest 行数与 Parquet 行数一致，读回的行与写入的行逐字节相等。
func TestParquetRoundTrip(t *testing.T) {
	rows := loadRealRows(t, 5000)
	firstRoot := t.TempDir()

	first, err := NewWriter(firstRoot).Write(Snapshot{
		SchemaVersion: SchemaVersion,
		Dataset:       realDataset,
		Rows:          rows,
	})
	if err != nil {
		t.Fatalf("第一次写失败: %v", err)
	}

	// manifest 行数 == Parquet 文件行数（独立打开文件数，不借读面的结论）
	dataPath := dataPathOf(firstRoot, first)
	file, err := os.Open(dataPath)
	if err != nil {
		t.Fatalf("打开数据文件失败: %v", err)
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		t.Fatalf("取数据文件信息失败: %v", err)
	}
	parquetFile, err := parquet.OpenFile(file, info.Size())
	if err != nil {
		_ = file.Close()
		t.Fatalf("打开 Parquet 失败: %v", err)
	}
	if parquetFile.NumRows() != first.RowCount {
		t.Fatalf("manifest 行数与 Parquet 行数不一致: manifest=%d parquet=%d", first.RowCount, parquetFile.NumRows())
	}
	if err := file.Close(); err != nil {
		t.Fatalf("关闭数据文件失败: %v", err)
	}
	if first.DataBytes != info.Size() {
		t.Fatalf("manifest 字节数与文件不一致: manifest=%d file=%d", first.DataBytes, info.Size())
	}
	t.Logf("E-V04-1 往返：rows=%d data_bytes=%d partition=%s/%s_%s hash=%s",
		first.RowCount, first.DataBytes, first.Partition.Dataset, first.Partition.From, first.Partition.To, first.ContentHash)

	// 排序确定性（E-V04-1 自己的判据，不借 TestLifecycle 兜底）：同一批行换入行顺序，
	// 写出的内容 hash 与分区坐标必须一模一样。
	//
	// 显式倒序而不是「随便打乱」：夹具本身已按 (trade_date, symbol, visible_at) 排好，
	// 倒序保证入行顺序一定与排序结果不同。少了这一段，删掉写侧的 `sortRows` 时
	// 本用例会存活（夹具已有序 ⇒ 排不排序都同 hash），等于 E-V04-1 全绿也不构成
	// 「排序确定」的证据。
	reversed := reversedRows(rows)
	if reversed[0] == rows[0] {
		t.Fatalf("倒序后首行没变，排序判据会失效: %+v", rows[0])
	}
	reorderedRoot := t.TempDir()
	reordered, err := NewWriter(reorderedRoot).Write(Snapshot{
		SchemaVersion: SchemaVersion,
		Dataset:       realDataset,
		Rows:          reversed,
	})
	if err != nil {
		t.Fatalf("倒序写失败: %v", err)
	}
	if reordered.ContentHash != first.ContentHash {
		t.Fatalf("入行顺序改变了内容 hash: sorted=%s reversed=%s", first.ContentHash, reordered.ContentHash)
	}
	if reordered.Partition != first.Partition {
		t.Fatalf("入行顺序改变了分区坐标: sorted=%+v reversed=%+v", first.Partition, reordered.Partition)
	}
	if reordered.RowCount != first.RowCount || reordered.DataBytes != first.DataBytes {
		t.Fatalf("入行顺序改变了落湖形状: sorted=(%d,%d) reversed=(%d,%d)",
			first.RowCount, first.DataBytes, reordered.RowCount, reordered.DataBytes)
	}

	// 读回：复算 hash 必须等于 manifest 登记值，行逐字节一致
	readBack, err := ReadHeap(manifestPathOf(firstRoot, first))
	if err != nil {
		t.Fatalf("堆读失败: %v", err)
	}
	if readBack.Manifest.ContentHash != first.ContentHash {
		t.Fatalf("读回 hash 与写入不一致: write=%s read=%s", first.ContentHash, readBack.Manifest.ContentHash)
	}
	if int64(len(readBack.Rows)) != first.RowCount {
		t.Fatalf("读回行数不一致: manifest=%d read=%d", first.RowCount, len(readBack.Rows))
	}
	assertRowsIdentical(t, sortedCopy(rows), readBack.Rows)

	// 再写：同一份内容写到新根目录，hash 必须与第一次相等（写→读→写三次一致）
	secondRoot := t.TempDir()
	second, err := NewWriter(secondRoot).Write(Snapshot{
		SchemaVersion: SchemaVersion,
		Dataset:       realDataset,
		Rows:          readBack.Rows,
	})
	if err != nil {
		t.Fatalf("第二次写失败: %v", err)
	}
	if second.ContentHash != first.ContentHash {
		t.Fatalf("写→读→写 hash 不稳定: first=%s second=%s", first.ContentHash, second.ContentHash)
	}
	if second.RowCount != first.RowCount || second.Partition != first.Partition {
		t.Fatalf("写→读→写形状不稳定: first=%+v second=%+v", first, second)
	}
	// 第三次取值来自第二次写的回读，确保「稳定」不是复用第一次结果
	third, err := ReadHeap(manifestPathOf(secondRoot, second))
	if err != nil {
		t.Fatalf("第二次读失败: %v", err)
	}
	if third.Manifest.ContentHash != first.ContentHash {
		t.Fatalf("第三次 hash 不一致: got=%s want=%s", third.Manifest.ContentHash, first.ContentHash)
	}
}

// TestSchemaMismatch 是 D-01 的具名用例：schema 版本不符时写侧拒绝且**不落文件**，
// 读侧遇到不认识的版本同样拒绝（不做兼容映射）。
//
// 毒药版本取 `v1`：它在 2026-12-01 的 `DATA-OHLCV-NULLABLE-FIELDS` 里被升成 `v2`
// （成交额/交易日数改 OPTIONAL），所以「拿旧版本写」正是最真实的不兼容场景。
func TestSchemaMismatch(t *testing.T) {
	rows := loadRealRows(t, 10)
	root := t.TempDir()

	_, err := NewWriter(root).Write(Snapshot{
		SchemaVersion: "v1",
		Dataset:       realDataset,
		Rows:          rows,
	})
	if !errors.Is(err, ErrSchemaMismatch) {
		t.Fatalf("写侧未按 schema 不符拒绝: %v", err)
	}
	entries, readErr := os.ReadDir(root)
	if readErr != nil && !os.IsNotExist(readErr) {
		t.Fatalf("读工作目录失败: %v", readErr)
	}
	if len(entries) != 0 {
		t.Fatalf("schema 不符仍然落了文件: %v", entries)
	}

	// 读侧：用一个接受 v1 的 writer 写出，v2 的读面必须拒绝
	v2Root := t.TempDir()
	manifest, err := NewWriter(v2Root, WithSchemaVersion("v1")).Write(Snapshot{
		SchemaVersion: "v1",
		Dataset:       realDataset,
		Rows:          rows,
	})
	if err != nil {
		t.Fatalf("v1 写失败: %v", err)
	}
	if _, err := ReadHeap(manifestPathOf(v2Root, manifest)); !errors.Is(err, ErrSchemaMismatch) {
		t.Fatalf("读侧未按 schema 不符拒绝: %v", err)
	}
}

// TestWriteRejectsInvalidSnapshot 覆盖写侧校验：任一坏输入都在落盘前失败。
func TestWriteRejectsInvalidSnapshot(t *testing.T) {
	valid := func() Snapshot {
		return Snapshot{
			SchemaVersion: SchemaVersion,
			Dataset:       realDataset,
			Rows:          loadRealRows(t, 3),
		}
	}
	cases := []struct {
		name   string
		mutate func(*Snapshot)
		want   error
	}{
		{"空快照", func(s *Snapshot) { s.Rows = nil }, ErrEmptySnapshot},
		{"缺数据集", func(s *Snapshot) { s.Dataset = "  " }, ErrInvalidSnapshot},
		{"空代码", func(s *Snapshot) { s.Rows[0].Symbol = "" }, ErrInvalidRow},
		{"坏日期", func(s *Snapshot) { s.Rows[0].TradeDate = "2026/09/24" }, ErrInvalidRow},
		{"价格为零", func(s *Snapshot) { s.Rows[0].Open = 0 }, ErrInvalidRow},
		{"价格为 NaN", func(s *Snapshot) { s.Rows[0].Close = math.NaN() }, ErrInvalidRow},
		{"价格为 Inf", func(s *Snapshot) { s.Rows[0].High = math.Inf(1) }, ErrInvalidRow},
		{"high 小于 low", func(s *Snapshot) { s.Rows[0].High = s.Rows[0].Low - 1 }, ErrInvalidRow},
		{"负成交量", func(s *Snapshot) { s.Rows[0].Volume = -1 }, ErrInvalidRow},
		{"负成交额", func(s *Snapshot) { s.Rows[0].Turnover = lakeF64Ptr(-1) }, ErrInvalidRow},
		{"负交易日数", func(s *Snapshot) { s.Rows[0].TradeDays = lakeI64Ptr(-1) }, ErrInvalidRow},
		{"成交额 NaN", func(s *Snapshot) { s.Rows[0].Turnover = lakeF64Ptr(math.NaN()) }, ErrInvalidRow},
		{"缺知识时间", func(s *Snapshot) { s.Rows[0].VisibleAtUnixNano = 0 }, ErrInvalidRow},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			snapshot := valid()
			tc.mutate(&snapshot)
			_, err := NewWriter(root).Write(snapshot)
			if !errors.Is(err, tc.want) {
				t.Fatalf("错误类型不符: got=%v want=%v", err, tc.want)
			}
			entries, readErr := os.ReadDir(root)
			if readErr != nil && !os.IsNotExist(readErr) {
				t.Fatalf("读工作目录失败: %v", readErr)
			}
			if len(entries) != 0 {
				t.Fatalf("坏输入仍然落了文件: %v", entries)
			}
		})
	}
}

// TestSortRowsDeterministic 钉住排序的三个键：trade_date → symbol → visible_at。
// 内容 hash 只认排序后的行，所以这套比较必须在并列时也给出确定顺序。
func TestSortRowsDeterministic(t *testing.T) {
	rows := []Row{
		{Symbol: "600000.SH", TradeDate: "2026-09-24", VisibleAtUnixNano: 2},
		{Symbol: "000001.SZ", TradeDate: "2026-09-24", VisibleAtUnixNano: 3},
		{Symbol: "000001.SZ", TradeDate: "2026-09-24", VisibleAtUnixNano: 1},
		{Symbol: "000001.SZ", TradeDate: "2026-09-23", VisibleAtUnixNano: 9},
	}
	sortRows(rows)
	want := []struct {
		symbol  string
		date    string
		visible int64
	}{
		{"000001.SZ", "2026-09-23", 9},
		{"000001.SZ", "2026-09-24", 1},
		{"000001.SZ", "2026-09-24", 3},
		{"600000.SH", "2026-09-24", 2},
	}
	for i := range want {
		got := rows[i]
		if got.Symbol != want[i].symbol || got.TradeDate != want[i].date || got.VisibleAtUnixNano != want[i].visible {
			t.Fatalf("第 %d 位排序不符: got=(%s,%s,%d) want=(%s,%s,%d)",
				i, got.Symbol, got.TradeDate, got.VisibleAtUnixNano,
				want[i].symbol, want[i].date, want[i].visible)
		}
	}
}

// TestWriteFileErrors 覆盖落盘失败的显式报错（目录不存在时不静默丢弃）。
func TestWriteFileErrors(t *testing.T) {
	missingDir := filepath.Join(t.TempDir(), "no-such-dir")
	if err := writeParquetFile(filepath.Join(missingDir, "x.parquet"), loadRealRows(t, 2)); err == nil {
		t.Fatal("数据文件目录不存在却写成功")
	}
	if err := writeManifestFile(filepath.Join(missingDir, "x.manifest.json"), Manifest{}); err == nil {
		t.Fatal("manifest 目录不存在却写成功")
	}
}

// TestManifestValidate 覆盖 manifest 自洽校验的每条拒绝分支。
func TestManifestValidate(t *testing.T) {
	snapshotRoot, manifest := writeRealSnapshot(t, 5)
	if err := manifest.Validate(); err != nil {
		t.Fatalf("刚写出的 manifest 校验失败: %v", err)
	}
	_ = snapshotRoot
	hash := strings.Repeat("a", 64)
	valid := Manifest{
		SchemaVersion: SchemaVersion,
		Partition:     Partition{Dataset: realDataset, From: "2026-09-24", To: "2026-09-24"},
		RowCount:      5,
		ContentHash:   hash,
		VisibleAt:     DefaultVisibleAtRule(),
		DataFile:      hash + dataSuffix,
		DataBytes:     1024,
		Compression:   CompressionSnappy,
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("基准 manifest 校验失败: %v", err)
	}
	cases := []struct {
		name   string
		mutate func(*Manifest)
		want   error
	}{
		{"schema 不符", func(m *Manifest) { m.SchemaVersion = "v9" }, ErrSchemaMismatch},
		{"缺 dataset", func(m *Manifest) { m.Partition.Dataset = "" }, ErrInvalidManifest},
		{"坏 from", func(m *Manifest) { m.Partition.From = "2026-13-01" }, ErrInvalidManifest},
		{"from 晚于 to", func(m *Manifest) { m.Partition.From = "2026-09-25" }, ErrInvalidManifest},
		{"行数非正", func(m *Manifest) { m.RowCount = 0 }, ErrInvalidManifest},
		{"hash 形状错", func(m *Manifest) { m.ContentHash = "ABC" }, ErrInvalidManifest},
		{"hash 非小写 hex", func(m *Manifest) { m.ContentHash = strings.Repeat("A", 64) }, ErrInvalidManifest},
		{"缺可见性口径", func(m *Manifest) { m.VisibleAt = VisibleAtRule{} }, ErrInvalidManifest},
		{"数据文件名越界", func(m *Manifest) { m.DataFile = filepath.Join("..", m.DataFile) }, ErrInvalidManifest},
		{"数据文件为空", func(m *Manifest) { m.DataBytes = 0 }, ErrInvalidManifest},
		{"缺压缩编码", func(m *Manifest) { m.Compression = "" }, ErrInvalidManifest},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			candidate := valid
			tc.mutate(&candidate)
			if err := candidate.Validate(); !errors.Is(err, tc.want) {
				t.Fatalf("错误类型不符: got=%v want=%v", err, tc.want)
			}
		})
	}
}
