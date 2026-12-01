package serving

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/ruoxizhnya/tellurion-contracts/domain/market"

	"tellurion-data/internal/lake"
)

// 只读研究快照导出（DATA-V2-READONLY-SNAPSHOT-EXPORT，`ADR-042` D1/D2/D6/D7/D10）。
//
// 导出 = **一次 resolve 的持久化**：身份直接复用六分量与 `dataset_snapshot_hash`，
// 不新建 Manifest、不重算一套更宽松的身份。包内每行都带 `visible_at`，
// 出现 `visible_at > as_of` 的行 ⇒ 导出失败（fail-visible，不静默丢弃）。
//
// 两种格式（`I-V04.P5`）：`json` 是包本体，`parquet` 落到 D-01 的文件湖（内容寻址），
// 包本体仍是 JSON（`ExportPackage.Lake` 记录湖侧坐标）。`export_id` 由
// `hash|as_of|format` 派生 ⇒ 同一份快照的两种格式不会共用一个存储坐标。

// exportFormatJSON 是研究快照的 JSON 包格式（字段与 `ExportPackage` 一致）。
// 它的常量值语义被既有验收钉住，不随新增格式变化。
const exportFormatJSON = "json"

// exportFormatParquet 是 Parquet 导出腿：行数据落 D-01 的文件湖，包记录仍进 bundle。
const exportFormatParquet = "parquet"

const (
	// exportLakeDataset 是 Parquet 导出的默认湖数据集名（列集对齐日线宽表）。
	exportLakeDataset = "market.ohlcv_daily_qfq"
	// exportDailyFrequency 是 Parquet 腿唯一支持的频率：湖行只有 `trade_date`
	// （ISO 日期），承载不了分钟级时刻，硬转会把盘中 bar 压成同一交易日（静默丢时刻）。
	exportDailyFrequency = "1d"
)

// exportIDHexLen 是 `export_id` 的长度：sha256(hash|as_of|format) 前 16 位。
// 它只是**存储坐标**，不是身份（身份是 `dataset_snapshot_hash`）。
const exportIDHexLen = 16

// ExportPackage 是导出包的持久化形状。
//
// `Metadata.DataVersion` 保留原值（否则身份 hash 不可复算），是否「已登记」
// 单独用 `DataVersionRegistered` 表达：false ⇒ 该版本不可用于重放一致性判定
// （`ADR-042` D7）。
type ExportPackage struct {
	ExportID              string                    `json:"export_id"`
	DatasetHash           string                    `json:"dataset_hash"`
	Format                string                    `json:"format"`
	AsOf                  time.Time                 `json:"as_of"`
	DataVersionRegistered bool                      `json:"data_version_registered"`
	Metadata              Metadata                  `json:"metadata"`
	Bars                  map[string][]market.OHLCV `json:"bars"`
	// Lake 只在 `format=parquet` 时出现：湖侧落地坐标与内容指纹。
	// JSON 腿没有湖对象，这里保持 nil（`omitempty`），不预置空结构。
	Lake *ExportLakeRef `json:"lake,omitempty"`
}

// ExportLakeRef 是 Parquet 导出腿在湖里的坐标（`I-V04.P5`）。
//
// 三个值配合使用：`ContentHash` 是湖侧内容地址（D-01 口径，读面会复算），
// `ContentDigest` 是**导出时**这批行投影回 bars 的内容指纹，导入侧重算它即可
// 证明「导出前后是同一批内容」；两者都不是身份（身份是 `dataset_hash`）。
type ExportLakeRef struct {
	Partition     lake.Partition `json:"partition"`
	ContentHash   string         `json:"content_hash"`
	DataFile      string         `json:"data_file"`
	RowCount      int64          `json:"row_count"`
	DataBytes     int64          `json:"data_bytes"`
	ContentDigest string         `json:"content_digest"`
}

// Export 是构建结果：包本体 + 确定性字节 + `sha256(bundle)`。
//
// `Digest` 不写进 JSON（自引用），由调用方以响应头 / 对象元信息携带，
// 用途是「同一请求两次字节一致」的自证。
type Export struct {
	Package ExportPackage
	Bundle  []byte
	Digest  string
}

// ExportDirection 是导出 / 导入的数据流向（`I-V21.P2`）。
//
// 只允许「生产 → 研发湖」；「研发 → 生产」是反写，显式拒绝。它与 D-06 的
// 转正方向互为镜像（转正只允许研发 → 生产）：两条路径各有自己的允许方向，
// 但都不允许把对方的方向反过来用。
type ExportDirection string

const (
	// ExportProductionToResearch 是导出腿唯一允许的方向。
	ExportProductionToResearch ExportDirection = "production_to_research"
	// ExportResearchToProduction 是导出 / 导入路径禁止的反写方向。
	ExportResearchToProduction ExportDirection = "research_to_production"
)

// ErrExportDirection 表示导出 / 导入方向不被允许（反写）。
var ErrExportDirection = errors.New("serving: export direction is not allowed")

// ExportOption 是 `BuildExport` 的构造选项。
type ExportOption func(*exportOptions)

// exportOptions 是导出腿的装配参数。
type exportOptions struct {
	lakeRoot      string
	lakeDataset   string
	stagingParent string
	direction     ExportDirection
}

func defaultExportOptions() exportOptions {
	return exportOptions{lakeDataset: exportLakeDataset, direction: ExportProductionToResearch}
}

// WithLakeRoot 指定 Parquet 导出的湖根目录（缺省 ⇒ Parquet 导出是参数错误，不猜落点）。
func WithLakeRoot(root string) ExportOption {
	return func(o *exportOptions) { o.lakeRoot = root }
}

// WithLakeDataset 指定湖内数据集名（缺省 `market.ohlcv_daily_qfq`）。
func WithLakeDataset(name string) ExportOption {
	return func(o *exportOptions) { o.lakeDataset = name }
}

// WithExportStagingParent 指定**预检**临时目录的父目录；缺省用系统临时目录。
//
// 预检目录无论成功失败都会被整目录删除（零残留是判据，不是尽力而为），
// 测试用它断言父目录下不留任何文件。
func WithExportStagingParent(dir string) ExportOption {
	return func(o *exportOptions) { o.stagingParent = dir }
}

// WithDirection 指定导出方向（缺省生产 → 研发）；反写方向一律拒绝且零写入。
func WithDirection(d ExportDirection) ExportOption {
	return func(o *exportOptions) { o.direction = d }
}

// BuildExport 把一次 `Snapshot` 的物化结果折成不可变导出包。
//
// 分诊：格式不认识 / 无 `as_of` / 方向反写 ⇒ ErrInvalidParameter / ErrExportDirection
// （调用方错误，不落盘）；行不可证明 PIT ⇒ ErrExportPITViolation（500，快照本身有问题）。
func BuildExport(ds Dataset, format string, opts ...ExportOption) (Export, error) {
	normalized, err := normalizeExportFormat(format)
	if err != nil {
		return Export{}, err
	}
	opt := defaultExportOptions()
	for _, apply := range opts {
		if apply != nil {
			apply(&opt)
		}
	}
	// 方向先判：反写请求不碰任何落盘（「零写入」是判据，不是承诺）。
	if err := checkExportDirection(opt.direction); err != nil {
		return Export{}, err
	}
	if ds.Metadata.AsOf.IsZero() {
		return Export{}, fmt.Errorf("%w: dataset %s has no as_of; an export is a point-in-time snapshot", ErrInvalidParameter, ds.Hash)
	}
	if err := validateExportPIT(ds.Bars, ds.Metadata.AsOf); err != nil {
		return Export{}, err
	}

	pkg := ExportPackage{
		ExportID:              deriveExportID(ds.Hash, ds.Metadata.AsOf, normalized),
		DatasetHash:           ds.Hash,
		Format:                normalized,
		AsOf:                  ds.Metadata.AsOf,
		DataVersionRegistered: IsRegisteredDataVersion(ds.Metadata.DataVersion),
		Metadata:              ds.Metadata,
		Bars:                  ds.Bars,
	}
	if normalized == exportFormatParquet {
		ref, err := writeParquetExport(ds, opt, pkg.ExportID)
		if err != nil {
			return Export{}, err
		}
		pkg.Lake = ref
	}
	bundle, err := json.Marshal(pkg)
	if err != nil {
		return Export{}, fmt.Errorf("serving: encode export %s: %w", pkg.ExportID, err)
	}
	sum := sha256.Sum256(bundle)
	return Export{Package: pkg, Bundle: bundle, Digest: hex.EncodeToString(sum[:])}, nil
}

// checkExportDirection 只放行「生产 → 研发湖」。
func checkExportDirection(d ExportDirection) error {
	switch d {
	case ExportProductionToResearch:
		return nil
	case ExportResearchToProduction:
		return fmt.Errorf("%w: 禁止反写（只允许 %s）", ErrExportDirection, ExportProductionToResearch)
	default:
		return fmt.Errorf("%w: 导出必须显式给出方向 %q（收到 %q）", ErrInvalidParameter, ExportProductionToResearch, d)
	}
}

// ImportRequest 是一次「湖 → serving」导入请求（`I-V21.P2` 的导入腿）。
type ImportRequest struct {
	// ManifestPath 是湖里那份导出的 manifest 路径
	// （`lake.ManifestPath(root, partition, content_hash)`）。
	ManifestPath string
	// Metadata 是导出包里记录的六分量回显：导入侧不另造身份。
	Metadata Metadata
	// Calendar 是身份派生所需的交易日轴（包内只带 `calendar_hash`，由调用方提供日历）。
	Calendar []time.Time
	// Direction 必须显式给出；导入与导出共用同一方向口径（生产 → 研发湖）。
	Direction ExportDirection
	// ExpectedHash / ExpectedDigest 是导出包记录的 `dataset_snapshot_hash` 与
	// 内容指纹（`ExportLakeRef.ContentDigest`）。非空即对账：不符 ⇒ 阻断，
	// 不返回任何数据集（「两侧 hash 不一致时阻断」）。
	ExpectedHash   string
	ExpectedDigest string
}

// ImportParquet 从湖读回一次 Parquet 导出并重建 serving 数据集。
//
// 它只读湖、不写任何存储（结构上就不具备「反写」能力）；身份仍由
// `Metadata.Identity` 派生，并与此前记录的 hash 逐项对账。
func ImportParquet(req ImportRequest) (Dataset, error) {
	if err := checkImportDirection(req.Direction); err != nil {
		return Dataset{}, err
	}
	path := strings.TrimSpace(req.ManifestPath)
	if path == "" {
		return Dataset{}, fmt.Errorf("%w: manifest path", ErrMissingParameter)
	}
	if req.Metadata.Frequency != exportDailyFrequency {
		return Dataset{}, fmt.Errorf("%w: parquet import only supports %s (frequency %q)",
			ErrInvalidParameter, exportDailyFrequency, req.Metadata.Frequency)
	}
	read, err := lake.ReadHeap(path)
	if err != nil {
		return Dataset{}, fmt.Errorf("serving: read parquet export: %w", err)
	}
	bars, digest, err := projectLakeRows(read.Rows, exportDailyFrequency)
	if err != nil {
		return Dataset{}, err
	}
	identity, err := req.Metadata.Identity(req.Calendar, IdentitySampling{
		Rows:    int64(len(read.Rows)),
		Symbols: len(bars),
		Digest:  digest,
	})
	if err != nil {
		return Dataset{}, err
	}
	if req.ExpectedHash != "" && identity.Hash != req.ExpectedHash {
		return Dataset{}, fmt.Errorf("%w: 导入身份 %s ≠ 导出包 %s（阻断，不返回数据集）",
			ErrIdentityMismatch, identity.Hash, req.ExpectedHash)
	}
	if req.ExpectedDigest != "" && digest != req.ExpectedDigest {
		return Dataset{}, fmt.Errorf("%w: 导入内容指纹 %s ≠ 导出包 %s（阻断，不返回数据集）",
			ErrIdentityMismatch, digest, req.ExpectedDigest)
	}
	return Dataset{
		Hash:     identity.Hash,
		Metadata: cloneMetadata(req.Metadata),
		Bars:     bars,
		Digest:   digest,
	}, nil
}

// checkImportDirection 与导出同口径：只接受「生产 → 研发湖」。
func checkImportDirection(d ExportDirection) error {
	switch d {
	case ExportProductionToResearch:
		return nil
	case ExportResearchToProduction:
		return fmt.Errorf("%w: 禁止反写（导入只接受 %s）", ErrExportDirection, ExportProductionToResearch)
	default:
		return fmt.Errorf("%w: 导入必须显式给出方向 %q（收到 %q）", ErrInvalidParameter, ExportProductionToResearch, d)
	}
}

// writeParquetExport 把快照落到湖里，返回湖侧坐标。
//
// 三段顺序是刻意的：
//  1. 预检在临时根里做（写 → 读回 → 逐行比对 + 内容指纹比对）；失败即返回，
//     临时目录由 defer 整棵删除，真实湖根**零产出**；
//  2. 预检通过才写真实湖根；
//  3. 比对两次的 `ContentHash`（导出前后 hash）：不一致即阻断。
func writeParquetExport(ds Dataset, opt exportOptions, exportID string) (*ExportLakeRef, error) {
	if strings.TrimSpace(opt.lakeRoot) == "" {
		return nil, fmt.Errorf("%w: parquet export needs a lake root (WithLakeRoot); export_id=%s",
			ErrInvalidParameter, exportID)
	}
	if ds.Metadata.Frequency != exportDailyFrequency {
		return nil, fmt.Errorf("%w: parquet export only supports %s (dataset frequency %q): lake rows carry trade_date without intraday time",
			ErrInvalidParameter, exportDailyFrequency, ds.Metadata.Frequency)
	}
	rows, err := lakeRowsForExport(ds.Bars)
	if err != nil {
		return nil, err
	}
	_, digest, err := projectLakeRows(rows, exportDailyFrequency)
	if err != nil {
		return nil, err
	}
	snapshot := lake.Snapshot{
		SchemaVersion: lake.SchemaVersion,
		Dataset:       opt.lakeDataset,
		Rows:          rows,
	}

	staging, err := os.MkdirTemp(opt.stagingParent, "tellurion-export-")
	if err != nil {
		return nil, fmt.Errorf("serving: create export staging dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(staging) }()

	staged, err := lake.NewWriter(staging).Write(snapshot)
	if err != nil {
		return nil, fmt.Errorf("serving: parquet export preflight: %w", err)
	}
	if _, err := verifyLakeRoundTrip(lake.ManifestPath(staging, staged.Partition, staged.ContentHash), rows, digest); err != nil {
		return nil, err
	}

	manifest, err := lake.NewWriter(opt.lakeRoot).Write(snapshot)
	if err != nil {
		return nil, fmt.Errorf("serving: write parquet export: %w", err)
	}
	if manifest.ContentHash != staged.ContentHash {
		return nil, fmt.Errorf("%w: 预检内容地址 %s ≠ 落地 %s（导出前后 hash 不一致，阻断）",
			ErrIdentityMismatch, staged.ContentHash, manifest.ContentHash)
	}
	return &ExportLakeRef{
		Partition:     manifest.Partition,
		ContentHash:   manifest.ContentHash,
		DataFile:      manifest.DataFile,
		RowCount:      manifest.RowCount,
		DataBytes:     manifest.DataBytes,
		ContentDigest: digest,
	}, nil
}

// verifyLakeRoundTrip 读回预检文件，逐行逐字段比对源行，并复算内容指纹。
//
// 读面本身会复算湖的内容 hash（不符即 `lake.ErrHashMismatch`），这里再做两层：
// 行级字段相等（防投影丢列）与投影回 bars 后的指纹相等（导出前后是同一批内容）。
func verifyLakeRoundTrip(manifestPath string, wantRows []lake.Row, wantDigest string) (lake.ReadResult, error) {
	read, err := lake.ReadHeap(manifestPath)
	if err != nil {
		return lake.ReadResult{}, fmt.Errorf("serving: parquet export read-back: %w", err)
	}
	if len(read.Rows) != len(wantRows) {
		return lake.ReadResult{}, fmt.Errorf("%w: parquet 读回 %d 行 ≠ 源 %d 行",
			ErrIdentityMismatch, len(read.Rows), len(wantRows))
	}
	want := append([]lake.Row(nil), wantRows...)
	sortLakeRows(want)
	for i := range want {
		if !sameLakeRow(want[i], read.Rows[i]) {
			return lake.ReadResult{}, fmt.Errorf("%w: 第 %d 行读回 %+v ≠ 源 %+v",
				ErrIdentityMismatch, i, read.Rows[i], want[i])
		}
	}
	_, gotDigest, err := projectLakeRows(read.Rows, exportDailyFrequency)
	if err != nil {
		return lake.ReadResult{}, err
	}
	if gotDigest != wantDigest {
		return lake.ReadResult{}, fmt.Errorf("%w: 导出前后内容指纹 %s ≠ %s",
			ErrIdentityMismatch, gotDigest, wantDigest)
	}
	return read, nil
}

// lakeRowsForExport 把 bars 投影成湖行（与 `lake.Row` 同列集）。
//
// 只承载日频：`trade_date` 只有日期，非 UTC 零点的 bar 会被压掉时刻，所以直接拒。
func lakeRowsForExport(bars map[string][]market.OHLCV) ([]lake.Row, error) {
	symbols := make([]string, 0, len(bars))
	for symbol := range bars {
		symbols = append(symbols, symbol)
	}
	sort.Strings(symbols)

	rows := make([]lake.Row, 0, len(bars))
	for _, symbol := range symbols {
		for _, bar := range bars[symbol] {
			date := bar.Date.UTC()
			if date.Hour() != 0 || date.Minute() != 0 || date.Second() != 0 || date.Nanosecond() != 0 {
				return nil, fmt.Errorf("%w: %s at %s 不是 UTC 零点交易日；Parquet 腿只承载日频 trade_date",
					ErrInvalidParameter, symbol, date.Format(time.RFC3339))
			}
			if bar.Symbol != "" && bar.Symbol != symbol {
				return nil, fmt.Errorf("%w: %s 序列里出现 %s 的 bar", ErrInvalidParameter, symbol, bar.Symbol)
			}
			// 缺成交额 / 缺交易日数原样保留成 nil（湖行 schema v2 的 OPTIONAL 列），
			// **不许**在这里折成 0：折了就等于把「源端没披露」改写成「确为 0」。
			rows = append(rows, lake.Row{
				Symbol:            symbol,
				TradeDate:         date.Format(identityDateLayout),
				Open:              bar.Open,
				High:              bar.High,
				Low:               bar.Low,
				Close:             bar.Close,
				Volume:            bar.Volume,
				Turnover:          copyPtr(bar.Turnover),
				TradeDays:         int64Ptr(bar.TradeDays),
				VisibleAtUnixNano: bar.VisibleAt.UnixNano(),
			})
		}
	}
	return rows, nil
}

// barsFromLakeRows 把湖行还原成 bars（频率取快照口径；湖行不带频率列）。
//
// 每个 symbol 的序列按 (trade_date, visible_at) 升序：`encodeBars` 只看序列顺序，
// 不排序就会让同一批行因为读回顺序不同算出两个指纹。
func barsFromLakeRows(rows []lake.Row, frequency string) (map[string][]market.OHLCV, error) {
	out := make(map[string][]market.OHLCV, len(rows))
	for i, row := range rows {
		date, err := time.Parse(identityDateLayout, row.TradeDate)
		if err != nil {
			return nil, fmt.Errorf("%w: 第 %d 行 trade_date %q 不是 ISO 日期", ErrInvalidParameter, i, row.TradeDate)
		}
		out[row.Symbol] = append(out[row.Symbol], market.OHLCV{
			Symbol:    row.Symbol,
			Date:      date.UTC(),
			Open:      row.Open,
			High:      row.High,
			Low:       row.Low,
			Close:     row.Close,
			Volume:    row.Volume,
			Turnover:  copyPtr(row.Turnover),
			TradeDays: intPtr(row.TradeDays),
			Frequency: market.Frequency(frequency),
			VisibleAt: row.VisibleAt(),
		})
	}
	for symbol := range out {
		series := out[symbol]
		sort.SliceStable(series, func(i, j int) bool {
			if !series[i].Date.Equal(series[j].Date) {
				return series[i].Date.Before(series[j].Date)
			}
			return series[i].VisibleAt.Before(series[j].VisibleAt)
		})
	}
	return out, nil
}

// projectLakeRows 把湖行还原成 bars 并给出内容指纹（与 `Dataset.Digest` 同源）。
func projectLakeRows(rows []lake.Row, frequency string) (map[string][]market.OHLCV, string, error) {
	bars, err := barsFromLakeRows(rows, frequency)
	if err != nil {
		return nil, "", err
	}
	_, digest, err := encodeBars(bars)
	if err != nil {
		return nil, "", err
	}
	return bars, digest, nil
}

// sortLakeRows 按湖的内容 hash 口径排序：`(trade_date, symbol, visible_at)`。
func sortLakeRows(rows []lake.Row) {
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].TradeDate != rows[j].TradeDate {
			return rows[i].TradeDate < rows[j].TradeDate
		}
		if rows[i].Symbol != rows[j].Symbol {
			return rows[i].Symbol < rows[j].Symbol
		}
		return rows[i].VisibleAtUnixNano < rows[j].VisibleAtUnixNano
	})
}

// sameLakeRow 逐字段比较（浮点按 IEEE-754 位模式，`-0.0` 与 `0.0` 也能判出差异）。
//
// 两个可空列先比「有没有值」再比值：nil 与 0 不是同一个事实。
func sameLakeRow(a, b lake.Row) bool {
	return a.Symbol == b.Symbol &&
		a.TradeDate == b.TradeDate &&
		math.Float64bits(a.Open) == math.Float64bits(b.Open) &&
		math.Float64bits(a.High) == math.Float64bits(b.High) &&
		math.Float64bits(a.Low) == math.Float64bits(b.Low) &&
		math.Float64bits(a.Close) == math.Float64bits(b.Close) &&
		math.Float64bits(a.Volume) == math.Float64bits(b.Volume) &&
		sameF64Ptr(a.Turnover, b.Turnover) &&
		sameI64Ptr(a.TradeDays, b.TradeDays) &&
		a.VisibleAtUnixNano == b.VisibleAtUnixNano
}

// sameF64Ptr / sameI64Ptr：nil 只与 nil 相等，非 nil 再按值比。
func sameF64Ptr(a, b *float64) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return math.Float64bits(*a) == math.Float64bits(*b)
}

func sameI64Ptr(a, b *int64) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// copyPtr / intPtr / int64Ptr 是可空列的搬运工具：nil 原样返回，非 nil 另存一份，
// 避免湖行与 bar 共享同一块内存（改一处会影响另一处）。
func copyPtr(v *float64) *float64 {
	if v == nil {
		return nil
	}
	x := *v
	return &x
}

func intPtr(v *int64) *int {
	if v == nil {
		return nil
	}
	x := int(*v)
	return &x
}

func int64Ptr(v *int) *int64 {
	if v == nil {
		return nil
	}
	x := int64(*v)
	return &x
}

// normalizeExportFormat 只做「空 = json、大小写/空白归一、其余拒绝」。
func normalizeExportFormat(raw string) (string, error) {
	format := strings.ToLower(strings.TrimSpace(raw))
	if format == "" {
		return exportFormatJSON, nil
	}
	switch format {
	case exportFormatJSON, exportFormatParquet:
		return format, nil
	default:
		return "", fmt.Errorf("%w: format %q is not supported (known: %s/%s)",
			ErrInvalidParameter, strings.TrimSpace(raw), exportFormatJSON, exportFormatParquet)
	}
}

// validateExportPIT 逐行验证「导出即 PIT」。按 symbol 排序遍历，错误因此可复现。
//
// 判据直接用 contracts 的 `market.OHLCV.VisibleBy`（`visible_at <= as_of`，
// 与 data 读面同一个谓词）；数值口径以那边为准，这里只负责分诊出两种消息。
// 两种格式共用这一关：Parquet 行的 `visible_at` 同样来自 bar，不另造 PIT 框架。
func validateExportPIT(bars map[string][]market.OHLCV, asOf time.Time) error {
	symbols := make([]string, 0, len(bars))
	for symbol := range bars {
		symbols = append(symbols, symbol)
	}
	sort.Strings(symbols)
	for _, symbol := range symbols {
		for _, bar := range bars[symbol] {
			if bar.VisibleAt.IsZero() {
				return fmt.Errorf("%w: %s at %s has no visible_at; it cannot be proven point-in-time",
					ErrExportPITViolation, symbol, bar.Date.Format(time.RFC3339))
			}
			if !bar.VisibleBy(asOf) {
				return fmt.Errorf("%w: %s visible_at %s is after as_of %s",
					ErrExportPITViolation, symbol, bar.VisibleAt.Format(time.RFC3339), asOf.Format(time.RFC3339))
			}
		}
	}
	return nil
}

// deriveExportID 由「数据集 hash + as_of + 格式」派生存储坐标：内容相同即
// 命中同一对象，换 `as_of` 就是另一份包（`ADR-042` D6/D10）。
func deriveExportID(hash string, asOf time.Time, format string) string {
	sum := sha256.Sum256([]byte(hash + "|" + asOf.UTC().Format(time.RFC3339Nano) + "|" + format))
	return hex.EncodeToString(sum[:])[:exportIDHexLen]
}
