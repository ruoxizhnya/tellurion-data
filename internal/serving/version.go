package serving

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"tellurion-data/internal/lake"
)

// data_version 的登记语义（DATA-V2-DATA-VERSION-SEMANTICS，`docs/dataflow.md` §2.3）：
//
//	<频率>:<水位日期>+n=<行数>#c=<内容指纹>
//
// 前三个分段是**批次坐标**，由 `store.DataVersion` 从库里读出：
//   - 频率：`1d` / `1m` / `15m`（15m 不物化，水位取 1m，见 `store.versionSource`）；
//   - 水位日期：该频率表的 `MAX(时间列)`，空表不编造（返回空串由 aggregator 拒收）；
//   - `n=`：该频率表的**全表行数**，补历史不改水位时它仍会变，是批次规模坐标。
//
// 第四段是**内容指纹** `#c=`，由本包按「解析后的票池 + 实际返回数据的确定性编码
// digest」算出（sha256 前 16 位十六进制）。它补上批次坐标的盲区：改一行行情
// （价格订正）不改水位也不改行数，只有内容指纹会变。
//
// 为什么不是查询时刻 / 日切时间戳：`data_version` 进 `dataset_snapshot_hash`，
// 同 hash ⇒ 同数据版本必须成立；时钟派生会让同一份数据在两天里算出两个身份
// （缓存全失效、重放不可复现）。
const (
	dataVersionContentMark           = "#c="
	dataVersionContentFingerprintLen = 16
)

// dataVersionPattern 是登记形状的唯一判据。水位段允许空格与 `+08` 时区
// （分钟表的时间列就是这样读出来的），所以用 `.+` 而不是日期正则。
var dataVersionPattern = regexp.MustCompile(`^(1m|15m|1d):(.+)\+n=([0-9]+)#c=([0-9a-f]{16})$`)

// DataVersion 是 `data_version` 解析后的分段视图。
type DataVersion struct {
	// Frequency 是批次坐标的频率分段（数据表口径，不一定是请求频率）。
	Frequency string
	// Watermark 是水位日期 / 时刻（该频率表的 `MAX(时间列)`）。
	Watermark string
	// Rows 是该频率表的全表行数。
	Rows int64
	// ContentFingerprint 是本次解析实际返回数据的内容指纹。
	ContentFingerprint string
}

// ParseDataVersion 解析登记形状；不登记（旧值、供应商批次号、空串）⇒ false。
//
// 导出面对「未登记」的处置是显式标注 + 禁止据此做重放一致性判定
// （`ADR-042` D7），所以这里只判形状，不猜语义。
func ParseDataVersion(raw string) (DataVersion, bool) {
	m := dataVersionPattern.FindStringSubmatch(strings.TrimSpace(raw))
	if m == nil {
		return DataVersion{}, false
	}
	rows, err := strconv.ParseInt(m[3], 10, 64)
	if err != nil {
		return DataVersion{}, false
	}
	return DataVersion{
		Frequency:          m[1],
		Watermark:          m[2],
		Rows:               rows,
		ContentFingerprint: m[4],
	}, true
}

// IsRegisteredDataVersion 报告 `data_version` 是否已是本包登记的语义形状。
func IsRegisteredDataVersion(raw string) bool {
	_, ok := ParseDataVersion(raw)
	return ok
}

// composeDataVersion 把批次坐标与内容指纹折成 `data_version`。
//
// `barsDigest` 是解析后数据集的确定性序列化指纹（`encodeBars` 的 sha256），
// 与 `Dataset.Digest` 同源：同一批行必然同值，改一行必然变。
func composeDataVersion(batch string, universe []string, barsDigest string) string {
	sum := sha256.Sum256([]byte(strings.Join(universe, "\x1f") + "\x00" + barsDigest))
	return batch + dataVersionContentMark + hex.EncodeToString(sum[:])[:dataVersionContentFingerprintLen]
}

// ─── 数据集统一身份（`I-V04.P4` + `I-V21.P1`）──────────────────────
//
// 身份的唯一来源是 `Metadata.snapshotInput`（`contracts.DatasetSnapshotInput`
// 是 `dataset_snapshot_hash` 的唯一定义处）：本段只做分量完备性检查与装箱，
// **不实现第二套 canonical 编码**，也不给 hash 加自己的前后缀。
//
// 「两态同 hash」的前提是**湖侧可比**（ADR-047 D6）：可比的那份内容地址
// （`LakeContentHash`）只能来自 D-01 的 `lake.Manifest`，本包不重算它、也不
// 用 `Dataset.Digest` 冒充它（两者口径不同）。缺湖侧地址的一侧不得声明一致。
//
// 后续两单的扩展点（本单只定形状，不改它们的行为）：
//   - D-06 转正记录引用 `DatasetIdentity.Hash` 与目标分区（`lake.Partition`）；
//   - D-08 快照回退用 `SameSnapshotAs` 比对回退前后的身份，并把身份下沉到
//     `Dataset` / 缓存条目（`cacheEntry` 持有 calendar，可免二次派生）。

var (
	// ErrIdentityMissing 表示身份分量缺失（典型：`data_version` 未登记）。
	// 语义是「身份缺失禁止转正」：调用方拿到它必须停止转正/导出，
	// 不许拿零值 hash 顶替（零值 hash 看起来像身份，实际什么都没承诺）。
	ErrIdentityMissing = errors.New("serving: dataset identity is incomplete")
	// ErrIdentityMismatch 表示两态对同一快照给出的身份不一致。
	ErrIdentityMismatch = errors.New("serving: dataset identity differs between states")
	// ErrIdentityIncomparable 表示至少一侧没有湖侧内容地址，两态比对无从谈起。
	// 「不可比」不是「一致」：静默降级成通过等于把没做的核对记成已做。
	ErrIdentityIncomparable = errors.New("serving: dataset identity has no lake-side content address to compare")
)

// identityDateLayout 是湖分区坐标的日期形状（与 `internal/lake` 的分区口径一致）。
const identityDateLayout = "2006-01-02"

// IdentityComponents 是 `dataset_snapshot_hash` 的六分量（QT-03 唯一定义）。
//
// 分量同时保留**原始值**与**派生指纹**：原始值供人读与下游回填，指纹供对拍。
// 两者分离就有漂移空间，所以 `Metadata.Identity` 先用 `validateEcho` 拦掉。
type IdentityComponents struct {
	Universe        []string  `json:"universe"`
	UniverseHash    string    `json:"universe_hash"`
	WindowStart     time.Time `json:"window_start"`
	WindowEnd       time.Time `json:"window_end"`
	Frequency       string    `json:"frequency"`
	DataVersion     string    `json:"data_version"`
	CalendarHash    string    `json:"calendar_hash"`
	AdjustmentBasis string    `json:"adjustment_basis"`
}

// IdentitySampling 记录身份对应的内容采样口径。
//
// 六分量回答「这份快照是什么」，采样口径回答「这次身份对上了多少内容」：
// 行数、有数据的标的数与内容指纹。它是**观测**而不是 hash 分量——同一身份
// 在不同取样上必须给出同一个 `Hash`，否则身份就不再是快照的身份。
type IdentitySampling struct {
	Rows    int64  `json:"rows"`
	Symbols int    `json:"symbols"`
	Digest  string `json:"digest"`
}

// DatasetIdentity 是一次数据集快照的统一身份（`I-V04.P4` + `I-V21.P1`）。
//
// 字段语义：
//   - `Hash` 是 `dataset_snapshot_hash`，由 `snapshotInput` 单一来源派生，
//     与 core / contracts 逐字节相等（`DATA-V2-DATASET-HASH-PARITY`）；
//   - `Components` 是六分量，缺任一即身份不成立（`ErrIdentityMissing`）；
//   - `DataVersion` 与 `Components.DataVersion` 同值，单独一字段是为了让下游
//     （转正记录 / 一致性报告）不必先拆分量；
//   - `Sampling` 是采样口径；
//   - `LakeContentHash` 是**湖侧（D-01）内容地址**，只在 `WithLakeContent`
//     核对过可比性之后才非空；空值 = 未在湖侧登记（两态比对不可用）。
type DatasetIdentity struct {
	Hash            string             `json:"dataset_snapshot_hash"`
	DataVersion     string             `json:"data_version"`
	Components      IdentityComponents `json:"components"`
	Sampling        IdentitySampling   `json:"sampling"`
	LakeContentHash string             `json:"lake_content_hash,omitempty"`
}

// missingIdentityComponent 返回第一个缺失的六分量名；空串表示齐备。
//
// `AsOf` 刻意不在检查项里：它是求值坐标、不是身份
// （`DATA-V2-SNAPSHOT-ASOF-NOT-IDENTITY`），同六分量、不同 as_of 必须同 hash。
func (m Metadata) missingIdentityComponent() string {
	switch {
	case len(m.Universe) == 0:
		return "universe"
	case m.WindowStart.IsZero():
		return "window_start"
	case m.WindowEnd.IsZero():
		return "window_end"
	case m.Frequency == "":
		return "frequency"
	case m.DataVersion == "":
		return "data_version"
	case m.CalendarHash == "":
		return "calendar_hash"
	case m.AdjustmentBasis == "":
		return "adjustment_basis"
	}
	return ""
}

// Identity 由 metadata + 交易日轴派生统一身份。
//
// 失败语义：
//   - 六分量缺任一 ⇒ `ErrIdentityMissing`（含「未登记 data_version」：
//     空串不是一种身份，它只是还没登记）；
//   - 回显与定义漂移 ⇒ `ErrSnapshotMismatch`（沿用 `validateEcho` 的既有语义）；
//   - 日历不可用 ⇒ 原样返回 `validateCalendar` 的错误。
//
// `sampling` 只是装箱，不参与 hash：调用方改采样不会改身份。
func (m Metadata) Identity(calendar []time.Time, sampling IdentitySampling) (DatasetIdentity, error) {
	if missing := m.missingIdentityComponent(); missing != "" {
		return DatasetIdentity{}, fmt.Errorf("%w: %s", ErrIdentityMissing, missing)
	}
	if err := validateCalendar(calendar); err != nil {
		return DatasetIdentity{}, err
	}
	if err := m.validateEcho(calendar); err != nil {
		return DatasetIdentity{}, err
	}
	return DatasetIdentity{
		Hash:        m.snapshotInput(calendar).Hash(),
		DataVersion: m.DataVersion,
		Components: IdentityComponents{
			Universe:        append([]string(nil), m.Universe...),
			UniverseHash:    m.UniverseHash,
			WindowStart:     m.WindowStart,
			WindowEnd:       m.WindowEnd,
			Frequency:       m.Frequency,
			DataVersion:     m.DataVersion,
			CalendarHash:    m.CalendarHash,
			AdjustmentBasis: m.AdjustmentBasis,
		},
		Sampling: sampling,
	}, nil
}

// identityPayload 是身份的确定性 JSON 形状（证据与两态对照表用）。
//
// 时间统一折成 UTC 的 RFC3339Nano：同一个时刻的不同时区写法不得产生两份载荷。
// `LakeContentHash` 不进载荷——它是从湖侧搬运来的值，不是身份分量。
type identityPayload struct {
	DatasetSnapshotHash string   `json:"dataset_snapshot_hash"`
	Universe            []string `json:"universe"`
	UniverseHash        string   `json:"universe_hash"`
	WindowStart         string   `json:"window_start"`
	WindowEnd           string   `json:"window_end"`
	Frequency           string   `json:"frequency"`
	DataVersion         string   `json:"data_version"`
	CalendarHash        string   `json:"calendar_hash"`
	AdjustmentBasis     string   `json:"adjustment_basis"`
	Rows                int64    `json:"rows"`
	Symbols             int      `json:"symbols"`
	ContentDigest       string   `json:"content_digest"`
}

// IdentityPayload 返回身份的确定性 JSON 载荷（供证据归档与两态对照表）。
//
// 它是**载荷**，不是第二套 hash 口径：身份仍是 `Hash`。证据侧对它调
// `internal/evidence.CanonicalHash` 取得归档指纹（同一 payload 键序无关）。
func (id DatasetIdentity) IdentityPayload() ([]byte, error) {
	payload := identityPayload{
		DatasetSnapshotHash: id.Hash,
		Universe:            id.Components.Universe,
		UniverseHash:        id.Components.UniverseHash,
		WindowStart:         id.Components.WindowStart.UTC().Format(time.RFC3339Nano),
		WindowEnd:           id.Components.WindowEnd.UTC().Format(time.RFC3339Nano),
		Frequency:           id.Components.Frequency,
		DataVersion:         id.Components.DataVersion,
		CalendarHash:        id.Components.CalendarHash,
		AdjustmentBasis:     id.Components.AdjustmentBasis,
		Rows:                id.Sampling.Rows,
		Symbols:             id.Sampling.Symbols,
		ContentDigest:       id.Sampling.Digest,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("serving: encode dataset identity: %w", err)
	}
	return raw, nil
}

// WithLakeContent 把湖侧（D-01）的 manifest 封进身份，返回带内容地址的副本。
//
// 这是与 D-01 的唯一适配点：**只调用** `lake.Manifest` 的公开面（`Validate`
// 与字段），不重算内容 hash（口径唯一在 `internal/lake`）。
//
// 封之前先判「可比」，不可比即拒绝而不是照抄：
//   - manifest 自身不自洽（`lake.Manifest.Validate` 不过）⇒ `ErrIdentityMismatch`；
//   - 已知采样行数与湖文件行数不等 ⇒ 不是同一份快照 ⇒ `ErrIdentityMismatch`；
//   - 湖分区（行首末交易日）越出身份窗口 ⇒ 不是同一窗口的快照 ⇒ `ErrIdentityMismatch`。
func (id DatasetIdentity) WithLakeContent(manifest lake.Manifest) (DatasetIdentity, error) {
	if id.Hash == "" {
		return DatasetIdentity{}, fmt.Errorf("%w: dataset_snapshot_hash", ErrIdentityMissing)
	}
	if err := manifest.Validate(); err != nil {
		return DatasetIdentity{}, fmt.Errorf("%w: 湖 manifest 不自洽: %v", ErrIdentityMismatch, err)
	}
	if id.Sampling.Rows > 0 && manifest.RowCount != id.Sampling.Rows {
		return DatasetIdentity{}, fmt.Errorf("%w: 采样 %d 行 ≠ 湖文件 %d 行",
			ErrIdentityMismatch, id.Sampling.Rows, manifest.RowCount)
	}
	if err := partitionWithinWindow(manifest.Partition, id.Components.WindowStart, id.Components.WindowEnd); err != nil {
		return DatasetIdentity{}, err
	}
	out := id
	out.LakeContentHash = manifest.ContentHash
	return out, nil
}

// SameSnapshotAs 判定两态是否指向同一快照（D-07 抽检 / D-08 回退的判据）。
//
// 判据是两条 hash 同时相等：`Hash`（六分量）与 `LakeContentHash`（湖侧内容
// 地址）。任一侧缺湖侧地址 ⇒ `ErrIdentityIncomparable`，不许当成一致。
func (id DatasetIdentity) SameSnapshotAs(other DatasetIdentity) error {
	if id.Hash == "" || other.Hash == "" {
		return fmt.Errorf("%w: dataset_snapshot_hash", ErrIdentityMissing)
	}
	if id.LakeContentHash == "" || other.LakeContentHash == "" {
		return fmt.Errorf("%w: %s vs %s", ErrIdentityIncomparable, id.LakeContentHash, other.LakeContentHash)
	}
	if id.Hash != other.Hash {
		return fmt.Errorf("%w: dataset_snapshot_hash %s ≠ %s", ErrIdentityMismatch, id.Hash, other.Hash)
	}
	if id.LakeContentHash != other.LakeContentHash {
		return fmt.Errorf("%w: lake content %s ≠ %s", ErrIdentityMismatch, id.LakeContentHash, other.LakeContentHash)
	}
	return nil
}

// partitionWithinWindow 校验湖分区落在身份窗口内（按 UTC 日历日比较）。
//
// 分区来自行首末 `trade_date`，窗口来自请求：分区只会比窗口**窄**。
// 越界说明这份湖文件不是这个身份的快照（例如导出了别的窗口），不得照抄内容地址。
func partitionWithinWindow(p lake.Partition, start, end time.Time) error {
	from, err := time.Parse(identityDateLayout, p.From)
	if err != nil {
		return fmt.Errorf("%w: 湖分区 from %q 不是 ISO 日期", ErrIdentityMismatch, p.From)
	}
	to, err := time.Parse(identityDateLayout, p.To)
	if err != nil {
		return fmt.Errorf("%w: 湖分区 to %q 不是 ISO 日期", ErrIdentityMismatch, p.To)
	}
	lo := time.Date(start.UTC().Year(), start.UTC().Month(), start.UTC().Day(), 0, 0, 0, 0, time.UTC)
	hi := time.Date(end.UTC().Year(), end.UTC().Month(), end.UTC().Day(), 0, 0, 0, 0, time.UTC)
	if from.Before(lo) || to.After(hi) {
		return fmt.Errorf("%w: 湖分区 %s..%s 越出身份窗口 %s..%s",
			ErrIdentityMismatch, p.From, p.To,
			lo.Format(identityDateLayout), hi.Format(identityDateLayout))
	}
	return nil
}
