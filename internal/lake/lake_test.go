package lake

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"encoding/csv"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"
	"time"
)

const (
	// realDataset 是夹具对应的真实数据集名（`market.ohlcv_daily_qfq` 的列集）。
	realDataset = "market.ohlcv_daily_qfq"
	// realFixturePath 是从部署库导出的真实切片：2026-09-24 ~ 2026-11-13 共 31 个交易日。
	realFixturePath = "testdata/ohlcv_qfq_20260924_20261113.csv.gz"
	// realFixtureRows 是夹具行数（导出时 `COPY 172581`，与 D-01 报告里登记的数字一致）。
	realFixtureRows = 172581
)

// loadRealRows 读取真实夹具的前 limit 行；limit <= 0 表示全量。
//
// 为什么用真实数据而不是合成行：真实行的字符串基数、字典页命中率与浮点尾数
// 都和合成数据不同，mmap/堆读的分配行为要在真数据上才有证据力。
func loadRealRows(tb testing.TB, limit int) []Row {
	tb.Helper()
	file, err := os.Open(realFixturePath)
	if err != nil {
		tb.Fatalf("打开真实夹具失败: %v", err)
	}
	defer func() { _ = file.Close() }()
	zr, err := gzip.NewReader(file)
	if err != nil {
		tb.Fatalf("解压真实夹具失败: %v", err)
	}
	defer func() { _ = zr.Close() }()

	reader := csv.NewReader(zr)
	header, err := reader.Read()
	if err != nil {
		tb.Fatalf("读夹具表头失败: %v", err)
	}
	want := []string{
		"symbol", "trade_date", "open", "high", "low", "close",
		"volume", "turnover", "trade_days", "visible_at",
	}
	if !reflect.DeepEqual(header, want) {
		tb.Fatalf("夹具列序变了，拒绝按位置解析：got %v want %v", header, want)
	}

	rows := make([]Row, 0, 4096)
	for limit <= 0 || len(rows) < limit {
		record, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			tb.Fatalf("读夹具第 %d 行失败: %v", len(rows)+2, err)
		}
		rows = append(rows, parseFixtureRow(tb, record))
	}
	if len(rows) == 0 {
		tb.Fatal("真实夹具没有数据行")
	}
	return rows
}

// parseFixtureRow 把一行 CSV 转成 Row；列序由调用方按表头校验过。
func parseFixtureRow(tb testing.TB, record []string) Row {
	tb.Helper()
	if len(record) != 10 {
		tb.Fatalf("夹具行列数不是 10: %d", len(record))
	}
	parseFloat := func(i int, name string) float64 {
		tb.Helper()
		v, err := strconv.ParseFloat(record[i], 64)
		if err != nil {
			tb.Fatalf("解析 %s=%q 失败: %v", name, record[i], err)
		}
		return v
	}
	tradeDays, err := strconv.ParseInt(record[8], 10, 64)
	if err != nil {
		tb.Fatalf("解析 trade_days=%q 失败: %v", record[8], err)
	}
	visibleAt, err := time.Parse(time.RFC3339, record[9])
	if err != nil {
		tb.Fatalf("解析 visible_at=%q 失败: %v", record[9], err)
	}
	turnover := parseFloat(7, "turnover")
	return Row{
		Symbol:            record[0],
		TradeDate:         record[1],
		Open:              parseFloat(2, "open"),
		High:              parseFloat(3, "high"),
		Low:               parseFloat(4, "low"),
		Close:             parseFloat(5, "close"),
		Volume:            parseFloat(6, "volume"),
		Turnover:          &turnover,
		TradeDays:         &tradeDays,
		VisibleAtUnixNano: visibleAt.UnixNano(),
	}
}

// lakeF64Ptr / lakeI64Ptr 造可空列的取值（nil = 源端未披露）。
func lakeF64Ptr(v float64) *float64 { return &v }

func lakeI64Ptr(v int64) *int64 { return &v }

// writeRealSnapshot 用真实夹具的前 rows 行写一份快照，返回根目录与 manifest。
func writeRealSnapshot(tb testing.TB, rows int) (string, Manifest) {
	tb.Helper()
	root := tb.TempDir()
	manifest, err := NewWriter(root).Write(Snapshot{
		SchemaVersion: SchemaVersion,
		Dataset:       realDataset,
		Rows:          loadRealRows(tb, rows),
	})
	if err != nil {
		tb.Fatalf("写快照失败: %v", err)
	}
	return root, manifest
}

// manifestPathOf 返回某根目录下已写快照的 manifest 路径。
func manifestPathOf(root string, manifest Manifest) string {
	return ManifestPath(root, manifest.Partition, manifest.ContentHash)
}

// dataPathOf 返回某快照的数据文件路径。
func dataPathOf(root string, manifest Manifest) string {
	return filepath.Join(manifest.Partition.Dir(root), manifest.DataFile)
}

// assertRowsIdentical 逐字段比对两批行：字符串直接比，浮点按 IEEE-754 位模式比。
//
// 用位模式而不是 `==`/JSON：`-0.0 == 0.0` 与 NaN 都会让 `==` 判不出差异，
// 而「mmap 读与堆读逐字节一致」要的正是位级一致。
func assertRowsIdentical(t *testing.T, want, got []Row) {
	t.Helper()
	if len(want) != len(got) {
		t.Fatalf("行数不一致: want=%d got=%d", len(want), len(got))
	}
	for i := range want {
		if !bytes.Equal(rowBytes(want[i]), rowBytes(got[i])) {
			t.Fatalf("第 %d 行不逐字节相等: want=%+v got=%+v", i, want[i], got[i])
		}
	}
}

// rowBytes 把一行按固定布局折成字节串（字符串 + 浮点位模式 + 整数字节序）。
//
// 可空列先写「是否存在」的标记字节，再写值：nil 与 0 必须判出差异，
// 否则「缺成交额」与「成交额 0」在比对里又会同形。
func rowBytes(row Row) []byte {
	var buf bytes.Buffer
	buf.WriteString(row.Symbol)
	buf.WriteByte(0)
	buf.WriteString(row.TradeDate)
	buf.WriteByte(0)
	for _, v := range []float64{row.Open, row.High, row.Low, row.Close, row.Volume} {
		var word [8]byte
		binary.LittleEndian.PutUint64(word[:], math.Float64bits(v))
		buf.Write(word[:])
	}
	if row.Turnover == nil {
		buf.WriteByte(0)
	} else {
		buf.WriteByte(1)
		var word [8]byte
		binary.LittleEndian.PutUint64(word[:], math.Float64bits(*row.Turnover))
		buf.Write(word[:])
	}
	if row.TradeDays == nil {
		buf.WriteByte(0)
	} else {
		buf.WriteByte(1)
		var word [8]byte
		binary.LittleEndian.PutUint64(word[:], uint64(*row.TradeDays))
		buf.Write(word[:])
	}
	var word [8]byte
	binary.LittleEndian.PutUint64(word[:], uint64(row.VisibleAtUnixNano))
	buf.Write(word[:])
	return buf.Bytes()
}

// sortedCopy 返回排序后的副本（改动不影响入参）。
func sortedCopy(rows []Row) []Row {
	out := append([]Row(nil), rows...)
	sortRows(out)
	return out
}

// reversedRows 返回倒序副本：用于「入行顺序不影响内容 hash」的判据。
func reversedRows(rows []Row) []Row {
	out := make([]Row, len(rows))
	for i := range rows {
		out[len(rows)-1-i] = rows[i]
	}
	return out
}

// rewriteManifest 读 manifest、改字段、写回去（模拟被篡改的 manifest）。
func rewriteManifest(t *testing.T, path string, mutate func(*Manifest)) {
	t.Helper()
	manifest, err := ReadManifest(path)
	if err != nil {
		t.Fatalf("读 manifest 失败: %v", err)
	}
	mutate(&manifest)
	if err := writeManifestFile(path, manifest); err != nil {
		t.Fatalf("写回 manifest 失败: %v", err)
	}
}

// errText 把 error 折成可读文本（测试断言里用，避免 nil 解引用）。
func errText(err error) string {
	if err == nil {
		return "<nil>"
	}
	return fmt.Sprintf("%v", err)
}
