// Package lake 是研发态不可变文件湖的最小可往返切片（`V-04.P1` / `I-V04.P1`）。
//
// 存在的理由：V2.0 的研发态要求「快照 → 列式文件 → 可复算身份」，而本仓此前
// 既没有 lake 包也没有列式依赖。本包先交第一个能往返的切片——一份快照写成
// Parquet 数据文件 + manifest，读回来内容 hash 必须与写入时逐字节一致；读路径
// 同时给「整文件进堆」与「mmap 零拷贝」两条，后者失败回退前者并留降级记录。
//
// 三条口径（ADR-051 §4）：
//   - 列式库唯一 = `parquet-go/parquet-go`，版本钉死；换版本或换库走新 ADR（D1/D2）；
//   - 「零拷贝」只覆盖**文件字节**，解码成 Go 值的分配不计入该主张（D3）；
//   - mmap 由本包承担（库不替调用方映射），映射失败必须回退堆读并留痕（D4/§6）。
//
// 本包不做：表结构演进（归 D-14/D-15）、服务面导出（归 D-04）、保留/压缩/归档（归 D-05）。
package lake

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// SchemaVersion 是湖里行数据的 schema 版本。
//
// 口径：行结构（列集 / 列类型 / 列含义）任何变化都必须升版本；历史文件不重写，
// 读面按 manifest 里的 schema_version 判兼容，不兼容即拒绝——不允许「读一半猜一半」。
//
// v2（2026-12-01，`DATA-OHLCV-NULLABLE-FIELDS`）：`turnover` / `trade_days` 两列由
// REQUIRED 改 OPTIONAL（Go 侧指针）。v1 靠「写 0」表达缺失，与「确为 0」同形，
// 下游无从分辨；v1 文件按上面的口径**显式拒绝**，不做「NULL 读成 0」的降级。
const SchemaVersion = "v2"

// 分区目录下的两种文件：内容寻址的数据文件与它的 manifest。
const (
	dataSuffix     = ".parquet"
	manifestSuffix = ".manifest.json"
)

// CompressionSnappy 是本包写数据文件用的压缩编码，写进 manifest 供回读与审计。
const CompressionSnappy = "snappy"

// VisibleAtColumn 是行里承载知识时间的列；口径来自 ADR-049 D6
// （导出/快照复用 data 的 visible_at，不另造 PIT 框架）。
const VisibleAtColumn = "visible_at_unix_nano"

// 本包的显式失败语义。调用方用 errors.Is 判定，不靠错误文本。
var (
	// ErrSchemaMismatch 表示 schema 版本与本包支持的版本不一致（写侧拒绝写、读侧拒绝读）。
	ErrSchemaMismatch = errors.New("lake: schema 版本不匹配")
	// ErrEmptySnapshot 表示快照没有任何行。
	ErrEmptySnapshot = errors.New("lake: 快照没有行")
	// ErrInvalidSnapshot 表示快照级字段不合法（如数据集为空）。
	ErrInvalidSnapshot = errors.New("lake: 快照不合法")
	// ErrInvalidRow 表示某一行不合法（坏日期 / 非有限价格 / 负成交量等）。
	ErrInvalidRow = errors.New("lake: 行不合法")
	// ErrInvalidManifest 表示 manifest 不自洽（缺字段 / hash 形状不对 / 数据文件名越界）。
	ErrInvalidManifest = errors.New("lake: manifest 不合法")
	// ErrRowCountMismatch 表示 manifest 行数与 Parquet 实际行数不一致。
	ErrRowCountMismatch = errors.New("lake: manifest 行数与 Parquet 行数不一致")
	// ErrHashMismatch 表示按读回的行复算的内容 hash 与 manifest 登记值不一致。
	ErrHashMismatch = errors.New("lake: 内容 hash 不一致")
)

// Row 是湖里的一行日频行情，列集对齐 `market.ohlcv_daily_qfq`。
//
// 两个时间列都用定点值，避免格式化与时区差异进入内容 hash：
// `trade_date` 是交易日（ISO 日期串 `YYYY-MM-DD`），`visible_at_unix_nano`
// 是知识时间（UTC 纳秒）。行在写之前按 (trade_date, symbol, visible_at) 排序，
// 内容 hash 只认排序后的序列。
//
// `Turnover` / `TradeDays` 是**指针（Parquet OPTIONAL，schema v2）**：nil = 源端
// 未披露（缺成交额是合法源端行为），0 = 确为 0。两者在内容 hash 里也不同形
// （`null` vs `0`）—— 湖里也不许把「不知道」写成 0。
type Row struct {
	Symbol            string   `parquet:"symbol" json:"symbol"`
	TradeDate         string   `parquet:"trade_date" json:"trade_date"`
	Open              float64  `parquet:"open" json:"open"`
	High              float64  `parquet:"high" json:"high"`
	Low               float64  `parquet:"low" json:"low"`
	Close             float64  `parquet:"close" json:"close"`
	Volume            float64  `parquet:"volume" json:"volume"`
	Turnover          *float64 `parquet:"turnover,optional" json:"turnover"`
	TradeDays         *int64   `parquet:"trade_days,optional" json:"trade_days"`
	VisibleAtUnixNano int64    `parquet:"visible_at_unix_nano" json:"visible_at_unix_nano"`
}

// VisibleAt 返回知识时间（UTC）。写侧把它折成纳秒，读侧还原成时间类型。
func (r Row) VisibleAt() time.Time { return time.Unix(0, r.VisibleAtUnixNano).UTC() }

// VisibleAtRule 是 manifest 里记录的可见性口径：列名 + 谓词。
//
// 本包不实现 PIT 过滤（归读面），只把口径钉进文件——同一个湖不允许有两套
// 「哪一列算可见」的说法。
type VisibleAtRule struct {
	Column string `json:"column"`
	Rule   string `json:"rule"`
}

// DefaultVisibleAtRule 返回本仓统一口径：`visible_at <= as_of`（知识时间）。
func DefaultVisibleAtRule() VisibleAtRule {
	return VisibleAtRule{Column: VisibleAtColumn, Rule: "visible_at <= as_of"}
}

// Partition 是一个分区坐标：数据集 + 交易日闭区间。
//
// 目录布局：`<root>/<dataset>/<from>_<to>/<content_hash>.parquet`（manifest 同目录）。
// 按时间分区是 `V-04a` 的要求；标的不再单独分层，标的维度由行内 `symbol` 承载，
// 避免「一个分区一个文件」把文件数放大到不可压缩。
type Partition struct {
	Dataset string `json:"dataset"`
	From    string `json:"from"`
	To      string `json:"to"`
}

// Validate 校验分区坐标：数据集非空，起止日期是 ISO 日期且 from <= to。
func (p Partition) Validate() error {
	if strings.TrimSpace(p.Dataset) == "" {
		return fmt.Errorf("%w: 分区缺 dataset", ErrInvalidManifest)
	}
	from, err := time.Parse(dateLayout, p.From)
	if err != nil {
		return fmt.Errorf("%w: 分区 from %q 不是 ISO 日期", ErrInvalidManifest, p.From)
	}
	to, err := time.Parse(dateLayout, p.To)
	if err != nil {
		return fmt.Errorf("%w: 分区 to %q 不是 ISO 日期", ErrInvalidManifest, p.To)
	}
	if from.After(to) {
		return fmt.Errorf("%w: 分区 from %s 晚于 to %s", ErrInvalidManifest, p.From, p.To)
	}
	return nil
}

// Dir 返回分区目录（不创建）。
func (p Partition) Dir(root string) string {
	return filepath.Join(root, p.Dataset, p.From+"_"+p.To)
}

// Manifest 是一个数据文件的身份与形状：schema 版本、分区坐标、行数、内容 hash、
// 可见性口径、数据文件名与字节数。
//
// 它是回读的唯一入口——没有 manifest 的 Parquet 文件不构成湖里的一份快照，
// 因为无从判定 schema 版本与内容身份。
type Manifest struct {
	SchemaVersion string        `json:"schema_version"`
	Partition     Partition     `json:"partition"`
	RowCount      int64         `json:"row_count"`
	ContentHash   string        `json:"content_hash"`
	VisibleAt     VisibleAtRule `json:"visible_at"`
	DataFile      string        `json:"data_file"`
	DataBytes     int64         `json:"data_bytes"`
	Compression   string        `json:"compression"`
	CreatedAt     time.Time     `json:"created_at"`
}

// Validate 校验 manifest 的自洽性；读面在解码数据之前必须过这一关。
func (m Manifest) Validate() error {
	if m.SchemaVersion != SchemaVersion {
		return fmt.Errorf("%w: manifest=%q 支持的=%q", ErrSchemaMismatch, m.SchemaVersion, SchemaVersion)
	}
	if err := m.Partition.Validate(); err != nil {
		return err
	}
	if m.RowCount <= 0 {
		return fmt.Errorf("%w: row_count=%d", ErrInvalidManifest, m.RowCount)
	}
	if !isContentHash(m.ContentHash) {
		return fmt.Errorf("%w: content_hash %q 不是 64 位小写 hex", ErrInvalidManifest, m.ContentHash)
	}
	if m.VisibleAt.Column == "" || m.VisibleAt.Rule == "" {
		return fmt.Errorf("%w: visible_at 口径缺失", ErrInvalidManifest)
	}
	if m.DataFile == "" || filepath.Base(m.DataFile) != m.DataFile {
		return fmt.Errorf("%w: data_file %q 必须是分区目录内的文件名", ErrInvalidManifest, m.DataFile)
	}
	if m.DataBytes <= 0 {
		return fmt.Errorf("%w: data_bytes=%d", ErrInvalidManifest, m.DataBytes)
	}
	if m.Compression == "" {
		return fmt.Errorf("%w: compression 缺失", ErrInvalidManifest)
	}
	return nil
}

// ManifestPath 返回某分区内某内容 hash 的 manifest 路径。
func ManifestPath(root string, partition Partition, contentHash string) string {
	return filepath.Join(partition.Dir(root), contentHash+manifestSuffix)
}

// ReadManifest 读 manifest 并做自洽校验（schema 版本不符即 ErrSchemaMismatch）。
func ReadManifest(path string) (Manifest, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return Manifest{}, fmt.Errorf("lake: 读取 manifest 失败: %w", err)
	}
	var m Manifest
	dec := json.NewDecoder(bytes.NewReader(raw))
	if err := dec.Decode(&m); err != nil {
		return Manifest{}, fmt.Errorf("lake: manifest %s 不是合法 JSON: %w", path, err)
	}
	if err := m.Validate(); err != nil {
		return Manifest{}, fmt.Errorf("lake: manifest %s: %w", path, err)
	}
	return m, nil
}

// writeManifestFile 原子写 manifest：先写同目录 `.tmp` 再改名，
// 避免半截 JSON 被回读当成一份快照。
func writeManifestFile(path string, m Manifest) error {
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return fmt.Errorf("lake: manifest 序列化失败: %w", err)
	}
	raw = append(raw, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return fmt.Errorf("lake: 写 manifest 失败: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("lake: 落 manifest 失败: %w", err)
	}
	return nil
}

// contentHash 是内容寻址的唯一口径：schema 版本 + 数据集 + **已排序**的行。
//
// 对齐 `internal/evidence.CanonicalHash` 的先例：只对结构化内容求 sha256，
// 不含创建时间、文件名与压缩编码，保证「同一份数据任何时候写都是同一个 hash」。
// 行内数值一律按最短可回读形式序列化（`encoding/json` 对 float64 的默认行为），
// 因此 hash 与写入顺序、文件字节布局都无关。
func contentHash(schemaVersion, dataset string, rows []Row) (string, error) {
	payload := struct {
		SchemaVersion string `json:"schema_version"`
		Dataset       string `json:"dataset"`
		Rows          []Row  `json:"rows"`
	}{SchemaVersion: schemaVersion, Dataset: dataset, Rows: rows}
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("lake: 内容 hash 序列化失败: %w", err)
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

// isContentHash 判定字符串是否为合法的 sha256 小写 hex（与 evidence 同口径）。
func isContentHash(s string) bool {
	if len(s) != sha256.Size*2 {
		return false
	}
	for _, c := range s {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}
