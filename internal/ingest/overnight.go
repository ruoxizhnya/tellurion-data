package ingest

// 隔夜指标（D-20 / `I-V32.P1`）：美股盘后到 A 股开盘前，策略要看的是
// USD/CNH、US10Y、A50、VIX 四个指标。本文件只做**指标登记与可见性口径**，
// 不做阈值判定（归 risk 的 `I-V32.P2`）。
//
// ADR-049 D5 是本文件存在的理由：海外指标的 `ingest_time` **不是**盘前可见
// 时刻——我们拿到它的时候，A 股可能已经开盘。所以盘前可见性给**三态字符串**，
// 海外指标固定「未覆盖」，绝不换算成 true/false：true 会让下游把「没覆盖」
// 读成「已验证可见」，false 又会被读成「确认不可见」，两者都是编的。
//
// 码表与 `market.overnight_indicators.indicator_code` 的 CHECK 约束逐字一致
// （`internal/schema/market.go`），改词表必须两边同时改。

import "fmt"

// 四个隔夜指标的稳定编码。
const (
	OvernightUSDCNH = "usd_cnh"
	OvernightUS10Y  = "us10y"
	OvernightA50    = "a50"
	OvernightVIX    = "vix"
)

// 盘前可见性三态。取值是**字符串**而不是 bool：缺失与未覆盖是两种不同事实，
// 用 bool 表达必然把其中一种压成另一种（ADR-049 D5）。
const (
	PremarketStateVisible     = "可见"
	PremarketStateNotCovered  = "未覆盖"
	PremarketStateUnavailable = "不可用"
)

// OvernightIndicator 是一个隔夜指标的登记项。
type OvernightIndicator struct {
	// Code 是稳定编码，与 overnight_indicators.indicator_code 同词表。
	Code string
	// Name 仅供日志与报表。
	Name string
	// Unit 是数值口径，落库到 overnight_indicators.unit。
	Unit string
	// Source 是主源 connector 名（必须是已注册的内置 connector）。
	Source string
	// Overseas 标记该指标的交易日历在境外。海外 ⇒ 盘前一律「未覆盖」。
	Overseas bool
}

// OvernightIndicators 返回四个隔夜指标的登记表（顺序稳定，供对账与报表）。
func OvernightIndicators() []OvernightIndicator {
	return []OvernightIndicator{
		{Code: OvernightUSDCNH, Name: "USD/CNH 离岸人民币", Unit: "CNH", Source: "yahoo_finance", Overseas: true},
		{Code: OvernightUS10Y, Name: "美债 10Y 收益率", Unit: "percent", Source: "yahoo_finance", Overseas: true},
		{Code: OvernightA50, Name: "富时中国 A50 指数", Unit: "index_point", Source: "alpha_vantage", Overseas: true},
		{Code: OvernightVIX, Name: "VIX 波动率指数", Unit: "index_point", Source: "alpha_vantage", Overseas: true},
	}
}

// LookupOvernightIndicator 按编码取登记项。未知编码返回错误而不是零值——
// 零值会被下游当成一个「没有源的指标」，静默通过。
func LookupOvernightIndicator(code string) (OvernightIndicator, error) {
	for _, ind := range OvernightIndicators() {
		if ind.Code == code {
			return ind, nil
		}
	}
	return OvernightIndicator{}, fmt.Errorf("%w: 未登记的隔夜指标 %q（已登记：%v）",
		ErrUnsupported, code, overnightCodes())
}

// PremarketVisibility 判定某指标在 A 股开盘前是否可用，返回三态之一。
//
// 判定顺序（先事实、后口径）：
//  1. 源不可用 ⇒ 「不可用」（指标今天根本没有值，谈可见性无意义）；
//  2. 海外指标 ⇒ 「未覆盖」（ADR-049 D5：不拿 ingest_time 冒充盘前可见）；
//  3. 其余（境内日历指标）⇒ 「可见」。
func PremarketVisibility(ind OvernightIndicator, sourceAvailable bool) (string, error) {
	if ind.Code == "" {
		return "", fmt.Errorf("%w: 隔夜指标缺 indicator_code", ErrDeclarationInvalid)
	}
	if !sourceAvailable {
		return PremarketStateUnavailable, nil
	}
	if ind.Overseas {
		return PremarketStateNotCovered, nil
	}
	return PremarketStateVisible, nil
}

// overnightCodes 返回全部编码，用于错误信息（顺序稳定）。
func overnightCodes() []string {
	inds := OvernightIndicators()
	out := make([]string, 0, len(inds))
	for _, ind := range inds {
		out = append(out, ind.Code)
	}
	return out
}
