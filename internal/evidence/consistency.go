package evidence

// 两态一致性抽检（`I-V21.P4` / E-V21-2）。
//
// 存在的理由：湖（Parquet）与宽表（PG/Timescale）是同一份数据的两个物化态，
// 「两态内容一致」不能只靠写路径的自觉，必须有一条**可复跑、可留证**的抽检：
// 按标的×交易日抽样，逐键比对两态内容的 canonical hash；不一致就返回错误并
// 阻断，而不是静默跳过或只打一行日志。
//
// 三条口径（与 ADR-047 D6 的「两态同 hash」一致）：
//  1. 比对键是「标的 + 交易日」；两侧同键必须各恰好一行，缺一侧或重复都算不一致
//     （缺一侧是「没做核对」，不是「一致」）；
//  2. 内容 hash 复用 `evidence.CanonicalHash`（键序无关、数值不折 float64），
//     不另造第二套规范化；
//  3. 抽样是**确定性**的：同一组键 + 同一 seed 必然得到同一批样本，
//     不受输入顺序、map 遍历顺序影响；比例与种子进报告，便于复跑。
//
// PIT：`Config.AsOf` 非零时按 `store/availability.go` 的同一谓词过滤
// （`visible_at` 为空 ⇒ 未知、晚于 as_of ⇒ 未来），两类被挡下的行都计数进报告，
// 不静默丢弃。本包只读该谓词语义，不 import store（避免证据包反向依赖存储层）。

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
)

var (
	// ErrConsistencyConfig 表示抽检配置非法（比例越界等）。
	ErrConsistencyConfig = errors.New("evidence: consistency audit config is invalid")
	// ErrConsistencyInput 表示抽检输入不可用（空键、坏日期、同键重复、坏 payload）。
	ErrConsistencyInput = errors.New("evidence: consistency audit input is invalid")
	// ErrConsistencyMismatch 表示抽检发现两态不一致；调用方必须据此阻断。
	ErrConsistencyMismatch = errors.New("evidence: consistency audit found mismatches")
)

// ConsistencyRow 是一态里的一行可比内容。
//
// `Payload` 必须是该行的完整业务内容（如 OHLCV 全部列），由调用方按其存储态
// 还原成同一形状；本包只做 canonical hash 与比对，不猜字段含义。
// `VisibleAt` 是 PIT 知识时间；零值表示「未登记可见性」，AsOf 非零时会被计为
// 未知并排除（与 store.PITGate 同口径）。
type ConsistencyRow struct {
	Symbol    string
	TradeDate string
	VisibleAt time.Time
	Payload   json.RawMessage
}

// ConsistencyConfig 是一次抽检的配置。
type ConsistencyConfig struct {
	// Ratio 是抽样比例，取值 (0, 1]；1 表示全量比对。
	Ratio float64
	// Seed 是固定种子；同一批键与同一种子必须得到同一批样本。
	Seed int64
	// AsOf 是 PIT 上界；零值表示不做 PIT 过滤（仅限离线核对）。
	AsOf time.Time
}

// ConsistencyMismatch 是一条不一致留痕（标的 / 交易日 / 两侧 hash / 原因）。
type ConsistencyMismatch struct {
	Symbol    string `json:"symbol"`
	TradeDate string `json:"trade_date"`
	LakeHash  string `json:"lake_hash,omitempty"`
	WideHash  string `json:"wide_hash,omitempty"`
	Reason    string `json:"reason"`
}

// ConsistencyReport 是一次抽检的结果。
type ConsistencyReport struct {
	Ratio          float64               `json:"ratio"`
	Seed           int64                 `json:"seed"`
	AsOf           time.Time             `json:"as_of,omitempty"`
	TotalKeys      int                   `json:"total_keys"`
	Sampled        int                   `json:"sampled"`
	DroppedUnknown int                   `json:"dropped_unknown"`
	DroppedFuture  int                   `json:"dropped_future"`
	Mismatches     []ConsistencyMismatch `json:"mismatches"`
}

// MismatchCount 返回不一致条数（0 即两态一致）。
func (r ConsistencyReport) MismatchCount() int { return len(r.Mismatches) }

// Markdown 把报告渲染成可入库的证据文件内容（E-V21-2）。
//
// 渲染只依赖报告本身：抽样比例、种子、样本数与不一致清单都在这里，
// 复跑时同一份输入得到同一份文本。
func (r ConsistencyReport) Markdown() string {
	var b strings.Builder
	b.WriteString("# E-V21-2 · 两态一致性抽检\n\n")
	fmt.Fprintf(&b, "- 抽样比例：%g\n", r.Ratio)
	fmt.Fprintf(&b, "- 固定种子：%d\n", r.Seed)
	if r.AsOf.IsZero() {
		b.WriteString("- PIT 上界：未设置（离线核对）\n")
	} else {
		fmt.Fprintf(&b, "- PIT 上界：%s\n", r.AsOf.UTC().Format(time.RFC3339Nano))
	}
	fmt.Fprintf(&b, "- 比对键总数：%d\n", r.TotalKeys)
	fmt.Fprintf(&b, "- 抽样样本数：%d\n", r.Sampled)
	fmt.Fprintf(&b, "- mismatch=%d\n", r.MismatchCount())
	fmt.Fprintf(&b, "- PIT 排除：未知可见性 %d 行、未来可见 %d 行\n\n", r.DroppedUnknown, r.DroppedFuture)
	if r.MismatchCount() == 0 {
		b.WriteString("抽样范围内两态内容 hash 全部一致，无不一致清单。\n")
		return b.String()
	}
	b.WriteString("## 不一致清单\n\n")
	b.WriteString("| 标的 | 交易日 | 湖 hash | 宽表 hash | 原因 |\n")
	b.WriteString("|---|---|---|---|---|\n")
	for _, m := range r.Mismatches {
		fmt.Fprintf(&b, "| %s | %s | %s | %s | %s |\n", m.Symbol, m.TradeDate, m.LakeHash, m.WideHash, m.Reason)
	}
	return b.String()
}

// AuditConsistency 按标的×交易日抽样比对湖与宽表两态的内容 hash。
//
// 不一致时返回携带完整报告的错误（errors.Is 可判 ErrConsistencyMismatch）；
// 报告本身始终返回，调用方可以据此落证据。配置/输入错误返回 ErrConsistencyConfig
// 或 ErrConsistencyInput，不与「内容不一致」混为一谈。
func AuditConsistency(lakeRows, wideRows []ConsistencyRow, cfg ConsistencyConfig) (ConsistencyReport, error) {
	report := ConsistencyReport{Ratio: cfg.Ratio, Seed: cfg.Seed, AsOf: cfg.AsOf}
	if math.IsNaN(cfg.Ratio) || cfg.Ratio <= 0 || cfg.Ratio > 1 {
		return report, fmt.Errorf("%w: ratio %v must be in (0, 1]", ErrConsistencyConfig, cfg.Ratio)
	}

	lake, droppedUnknown, droppedFuture, err := indexConsistencyRows(lakeRows, cfg.AsOf)
	if err != nil {
		return report, err
	}
	wide, wUnknown, wFuture, err := indexConsistencyRows(wideRows, cfg.AsOf)
	if err != nil {
		return report, err
	}
	report.DroppedUnknown = droppedUnknown + wUnknown
	report.DroppedFuture = droppedFuture + wFuture

	keys := unionKeys(lake, wide)
	report.TotalKeys = len(keys)
	if len(keys) == 0 {
		return report, nil
	}
	sampled := sampleConsistencyKeys(keys, cfg.Ratio, cfg.Seed)
	report.Sampled = len(sampled)

	for _, key := range sampled {
		lakeRow, okLake := lake[key]
		wideRow, okWide := wide[key]
		symbol, date := splitConsistencyKey(key)
		switch {
		case !okLake:
			report.Mismatches = append(report.Mismatches, ConsistencyMismatch{
				Symbol: symbol, TradeDate: date, WideHash: mustHash(wideRow.Payload), Reason: "missing_on_lake",
			})
			continue
		case !okWide:
			report.Mismatches = append(report.Mismatches, ConsistencyMismatch{
				Symbol: symbol, TradeDate: date, LakeHash: mustHash(lakeRow.Payload), Reason: "missing_on_wide",
			})
			continue
		}
		lakeHash, err := CanonicalHash(lakeRow.Payload)
		if err != nil {
			return report, fmt.Errorf("%w: lake %s: %v", ErrConsistencyInput, key, err)
		}
		wideHash, err := CanonicalHash(wideRow.Payload)
		if err != nil {
			return report, fmt.Errorf("%w: wide %s: %v", ErrConsistencyInput, key, err)
		}
		if lakeHash == wideHash {
			continue
		}
		report.Mismatches = append(report.Mismatches, ConsistencyMismatch{
			Symbol: symbol, TradeDate: date, LakeHash: lakeHash, WideHash: wideHash, Reason: "content_hash_differs",
		})
	}
	if report.MismatchCount() > 0 {
		first := report.Mismatches[0]
		return report, fmt.Errorf("%w: %d/%d sampled keys differ（首个：%s %s，%s）",
			ErrConsistencyMismatch, report.MismatchCount(), report.Sampled,
			first.Symbol, first.TradeDate, first.Reason)
	}
	return report, nil
}

// indexConsistencyRows 把一态的行按「标的|交易日」建索引，并落实 PIT 过滤。
//
// 同键重复直接报错：两行同键意味着这一态对同一标的同一天有两个说法，
// 抽检无从判定抽到的是哪一行。
func indexConsistencyRows(rows []ConsistencyRow, asOf time.Time) (map[string]ConsistencyRow, int, int, error) {
	out := make(map[string]ConsistencyRow, len(rows))
	droppedUnknown := 0
	droppedFuture := 0
	for i, row := range rows {
		key, err := consistencyKey(row)
		if err != nil {
			return nil, 0, 0, fmt.Errorf("%w: row[%d]: %v", ErrConsistencyInput, i, err)
		}
		if !asOf.IsZero() {
			switch {
			case row.VisibleAt.IsZero():
				droppedUnknown++
				continue
			case row.VisibleAt.After(asOf):
				droppedFuture++
				continue
			}
		}
		if _, dup := out[key]; dup {
			return nil, 0, 0, fmt.Errorf("%w: duplicate key %q", ErrConsistencyInput, key)
		}
		out[key] = row
	}
	return out, droppedUnknown, droppedFuture, nil
}

// consistencyKey 返回归一化后的比对键；空标的或非 ISO 日期即输入错误。
func consistencyKey(row ConsistencyRow) (string, error) {
	symbol := strings.TrimSpace(row.Symbol)
	date := strings.TrimSpace(row.TradeDate)
	if symbol == "" {
		return "", errors.New("symbol is empty")
	}
	if date == "" {
		return "", errors.New("trade_date is empty")
	}
	parsed, err := time.Parse("2006-01-02", date)
	if err != nil {
		return "", fmt.Errorf("trade_date %q is not an ISO date", date)
	}
	return symbol + "|" + parsed.Format("2006-01-02"), nil
}

// splitConsistencyKey 拆回标的与交易日（报告用）；键由 consistencyKey 产出。
func splitConsistencyKey(key string) (string, string) {
	symbol, date, _ := strings.Cut(key, "|")
	return symbol, date
}

// unionKeys 返回两态键的并集（排序，保证报告稳定）。
func unionKeys(lake, wide map[string]ConsistencyRow) []string {
	seen := make(map[string]struct{}, len(lake)+len(wide))
	for key := range lake {
		seen[key] = struct{}{}
	}
	for key := range wide {
		seen[key] = struct{}{}
	}
	keys := make([]string, 0, len(seen))
	for key := range seen {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// sampleConsistencyKeys 按「sha256(seed|key) 排序后取前 ceil(ratio*N)」抽样。
//
// 这样抽样数只由 N 与比例决定（不会因哈希取模的随机性抽到 0 条），
// 且同一 seed 下样本与输入顺序无关。排序用哈希值，平手再按键名，结果可复现。
func sampleConsistencyKeys(keys []string, ratio float64, seed int64) []string {
	if len(keys) == 0 {
		return nil
	}
	want := int(math.Ceil(ratio * float64(len(keys))))
	if want < 1 {
		want = 1
	}
	if want > len(keys) {
		want = len(keys)
	}
	type ranked struct {
		key  string
		rank [sha256.Size]byte
	}
	rankedKeys := make([]ranked, 0, len(keys))
	for _, key := range keys {
		rankedKeys = append(rankedKeys, ranked{key: key, rank: consistencyRank(seed, key)})
	}
	sort.Slice(rankedKeys, func(i, j int) bool {
		cmp := strings.Compare(string(rankedKeys[i].rank[:]), string(rankedKeys[j].rank[:]))
		if cmp != 0 {
			return cmp < 0
		}
		return rankedKeys[i].key < rankedKeys[j].key
	})
	out := make([]string, 0, want)
	for i := 0; i < want; i++ {
		out = append(out, rankedKeys[i].key)
	}
	return out
}

// consistencyRank 是（seed, key）的确定性排序权重。
func consistencyRank(seed int64, key string) [sha256.Size]byte {
	var seedBytes [8]byte
	binary.BigEndian.PutUint64(seedBytes[:], uint64(seed))
	sum := sha256.Sum256(append(seedBytes[:], []byte("\x1f"+key)...))
	return sum
}

// mustHash 只用于「另一侧缺行」的留痕：缺行侧没有 payload，不能算 hash，
// 这里返回空串；保留函数是为了让两侧字段填写方式一致。
func mustHash(payload json.RawMessage) string {
	if len(payload) == 0 {
		return ""
	}
	hash, err := CanonicalHash(payload)
	if err != nil {
		return ""
	}
	return hash
}
