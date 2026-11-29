package serving

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strconv"
	"strings"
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
