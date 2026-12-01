package lake

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/parquet-go/parquet-go"
	"github.com/parquet-go/parquet-go/compress/snappy"
)

// dateLayout 是 `trade_date` 的唯一格式（与 `market.ohlcv_daily_qfq.trade_date`
// 的 ISO 输出一致），排序与分区切分都按它做字典序比较。
const dateLayout = "2006-01-02"

// Snapshot 是一份待落湖的快照：同一数据集、同一 schema 版本的一批行。
type Snapshot struct {
	SchemaVersion string
	Dataset       string
	Rows          []Row
}

// Writer 把快照写成 Parquet 数据文件 + manifest。
//
// 只追加：同名（同内容 hash）文件写同样的字节，不删旧文件；生命周期
// （保留/压缩/归档）不在这里，归 D-05。
type Writer struct {
	root          string
	schemaVersion string
}

// WriterOption 是 Writer 的构造选项。
type WriterOption func(*Writer)

// WithSchemaVersion 指定本 writer 接受的 schema 版本（默认 SchemaVersion）。
//
// 它只服务「写侧显式拒绝不兼容快照」这一条：版本比较不做任何兼容映射，
// 不兼容即报错且不落文件。
func WithSchemaVersion(v string) WriterOption {
	return func(w *Writer) { w.schemaVersion = v }
}

// NewWriter 返回写入 root 下文件湖的 Writer。
func NewWriter(root string, opts ...WriterOption) *Writer {
	w := &Writer{root: root, schemaVersion: SchemaVersion}
	for _, opt := range opts {
		opt(w)
	}
	return w
}

// Write 校验 → 排序 → 求 hash → 写 Parquet → 写 manifest，返回该快照的 manifest。
//
// 校验全部在落盘之前完成：schema 版本不符、空快照、坏行、坏分区都直接返回错误，
// **不留下任何文件**（实现设计对 `TestSchemaMismatch` 的判据）。
func (w *Writer) Write(snap Snapshot) (Manifest, error) {
	if snap.SchemaVersion != w.schemaVersion {
		return Manifest{}, fmt.Errorf("%w: 快照=%q writer=%q", ErrSchemaMismatch, snap.SchemaVersion, w.schemaVersion)
	}
	if strings.TrimSpace(snap.Dataset) == "" {
		return Manifest{}, fmt.Errorf("%w: dataset 为空", ErrInvalidSnapshot)
	}
	if len(snap.Rows) == 0 {
		return Manifest{}, ErrEmptySnapshot
	}
	rows := append([]Row(nil), snap.Rows...)
	for i := range rows {
		if err := validateRow(rows[i]); err != nil {
			return Manifest{}, fmt.Errorf("%w: 第 %d 行: %v", ErrInvalidRow, i, err)
		}
	}
	sortRows(rows)

	partition := partitionOf(snap.Dataset, rows)
	if err := partition.Validate(); err != nil {
		return Manifest{}, err
	}
	hash, err := contentHash(snap.SchemaVersion, snap.Dataset, rows)
	if err != nil {
		return Manifest{}, err
	}

	dir := partition.Dir(w.root)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return Manifest{}, fmt.Errorf("lake: 创建分区目录失败: %w", err)
	}
	dataPath := filepath.Join(dir, hash+dataSuffix)
	if err := writeParquetFile(dataPath, rows); err != nil {
		return Manifest{}, err
	}
	info, err := os.Stat(dataPath)
	if err != nil {
		return Manifest{}, fmt.Errorf("lake: 读数据文件大小失败: %w", err)
	}

	manifest := Manifest{
		SchemaVersion: snap.SchemaVersion,
		Partition:     partition,
		RowCount:      int64(len(rows)),
		ContentHash:   hash,
		VisibleAt:     DefaultVisibleAtRule(),
		DataFile:      hash + dataSuffix,
		DataBytes:     info.Size(),
		Compression:   CompressionSnappy,
		CreatedAt:     time.Now().UTC(),
	}
	if err := writeManifestFile(ManifestPath(w.root, partition, hash), manifest); err != nil {
		return Manifest{}, err
	}
	return manifest, nil
}

// validateRow 校验单行的形状：股票代码非空、交易日是 ISO 日期、价格为正且有限、
// high >= low、量额非负有限、知识时间已给出。
//
// 这些是「文件能被别的读者当行情用」的最低要求；更细的数据质量门在
// `internal/ingest` 的闸门里，不在这里重复实现。
func validateRow(r Row) error {
	if strings.TrimSpace(r.Symbol) == "" {
		return fmt.Errorf("symbol 为空")
	}
	if _, err := time.Parse(dateLayout, r.TradeDate); err != nil {
		return fmt.Errorf("trade_date %q 不是 ISO 日期", r.TradeDate)
	}
	for _, p := range []struct {
		name string
		v    float64
	}{
		{"open", r.Open},
		{"high", r.High},
		{"low", r.Low},
		{"close", r.Close},
	} {
		if math.IsNaN(p.v) || math.IsInf(p.v, 0) || p.v <= 0 {
			return fmt.Errorf("%s=%v 必须是正有限值", p.name, p.v)
		}
	}
	if r.High < r.Low {
		return fmt.Errorf("high=%v 小于 low=%v", r.High, r.Low)
	}
	for _, p := range []struct {
		name string
		v    float64
	}{
		{"volume", r.Volume},
	} {
		if math.IsNaN(p.v) || math.IsInf(p.v, 0) || p.v < 0 {
			return fmt.Errorf("%s=%v 必须是非负有限值", p.name, p.v)
		}
	}
	// nil = 源端未披露（合法）；非 nil 仍要过「非负有限」——0 是确为 0，不是缺失。
	if r.Turnover != nil {
		if math.IsNaN(*r.Turnover) || math.IsInf(*r.Turnover, 0) || *r.Turnover < 0 {
			return fmt.Errorf("turnover=%v 必须是非负有限值", *r.Turnover)
		}
	}
	if r.TradeDays != nil && *r.TradeDays < 0 {
		return fmt.Errorf("trade_days=%d 不能为负", *r.TradeDays)
	}
	if r.VisibleAtUnixNano <= 0 {
		return fmt.Errorf("visible_at_unix_nano=%d 缺失", r.VisibleAtUnixNano)
	}
	return nil
}

// sortRows 按 (trade_date, symbol, visible_at) 排序，保证内容 hash 与写入顺序无关。
func sortRows(rows []Row) {
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].TradeDate != rows[j].TradeDate {
			return rows[i].TradeDate < rows[j].TradeDate
		}
		if rows[i].Symbol != rows[j].Symbol {
			return rows[i].Symbol < rows[j].Symbol
		}
		return rows[i].VisibleAtUnixNano < rows[j].VisibleAtUnixNano
	})
}

// partitionOf 从已排序行推出分区坐标：起止交易日即首末行的 trade_date。
func partitionOf(dataset string, rows []Row) Partition {
	return Partition{
		Dataset: dataset,
		From:    rows[0].TradeDate,
		To:      rows[len(rows)-1].TradeDate,
	}
}

// writeParquetFile 原子写数据文件：先写 `.tmp`，成功后改名。
//
// 压缩编码钉 snappy 并写进 manifest：同一份行在不同编码下文件字节不同，
// 回读与审计需要知道用的是哪一种。
func writeParquetFile(path string, rows []Row) error {
	tmp := path + ".tmp"
	file, err := os.Create(tmp)
	if err != nil {
		return fmt.Errorf("lake: 创建数据文件失败: %w", err)
	}
	cleanup := func() {
		_ = os.Remove(tmp)
	}

	writer := parquet.NewGenericWriter[Row](file, parquet.Compression(&snappy.Codec{}))
	if _, err := writer.Write(rows); err != nil {
		_ = writer.Close()
		_ = file.Close()
		cleanup()
		return fmt.Errorf("lake: 写 Parquet 行失败: %w", err)
	}
	if err := writer.Close(); err != nil {
		_ = file.Close()
		cleanup()
		return fmt.Errorf("lake: 关闭 Parquet writer 失败: %w", err)
	}
	if err := file.Close(); err != nil {
		cleanup()
		return fmt.Errorf("lake: 关闭数据文件失败: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		cleanup()
		return fmt.Errorf("lake: 落数据文件失败: %w", err)
	}
	return nil
}
