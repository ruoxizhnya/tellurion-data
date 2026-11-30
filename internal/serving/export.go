package serving

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/ruoxizhnya/tellurion-contracts/domain/market"
)

// 只读研究快照导出（DATA-V2-READONLY-SNAPSHOT-EXPORT，`ADR-042` D1/D2/D6/D7/D10）。
//
// 导出 = **一次 resolve 的持久化**：身份直接复用六分量与 `dataset_snapshot_hash`，
// 不新建 Manifest、不重算一套更宽松的身份。包内每行都带 `visible_at`，
// 出现 `visible_at > as_of` 的行 ⇒ 导出失败（fail-visible，不静默丢弃）。

// exportFormatJSON 是今天唯一的导出格式（不引压缩/列式，避免第二套编码口径）。
const exportFormatJSON = "json"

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

// BuildExport 把一次 `Snapshot` 的物化结果折成不可变导出包。
//
// 分诊：格式不认识 / 无 `as_of` ⇒ ErrInvalidParameter（调用方错误）；
// 行不可证明 PIT ⇒ ErrExportPITViolation（500，快照本身有问题）。
func BuildExport(ds Dataset, format string) (Export, error) {
	normalized, err := normalizeExportFormat(format)
	if err != nil {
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
	bundle, err := json.Marshal(pkg)
	if err != nil {
		return Export{}, fmt.Errorf("serving: encode export %s: %w", pkg.ExportID, err)
	}
	sum := sha256.Sum256(bundle)
	return Export{Package: pkg, Bundle: bundle, Digest: hex.EncodeToString(sum[:])}, nil
}

// normalizeExportFormat 只做「空 = json、大小写/空白归一、其余拒绝」。
func normalizeExportFormat(raw string) (string, error) {
	format := strings.ToLower(strings.TrimSpace(raw))
	if format == "" {
		return exportFormatJSON, nil
	}
	if format != exportFormatJSON {
		return "", fmt.Errorf("%w: format %q is not supported (known: %s)", ErrInvalidParameter, strings.TrimSpace(raw), exportFormatJSON)
	}
	return format, nil
}

// validateExportPIT 逐行验证「导出即 PIT」。按 symbol 排序遍历，错误因此可复现。
//
// 判据直接用 contracts 的 `market.OHLCV.VisibleBy`（`visible_at <= as_of`，
// 与 data 读面同一个谓词）；数值口径以那边为准，这里只负责分诊出两种消息。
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
