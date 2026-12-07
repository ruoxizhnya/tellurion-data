package universe

// resolve.go 是「显式 symbols + 逐票上市/退市窗口」的 as-of 解析。
//
// 三条硬口径（设计 §7.2 / §9.1）：
//
//  1. **不冒充 PIT**：解析结果永远带 `pit_assertion=not_asserted` 且
//     `pit_eligible=false`。显式名单是事后构造的研究夹具，不是当时全市场
//     可知的 PIT Universe；bar 读取仍由 data 的 `ReadBarsAsOf` 执行 PIT 闸门。
//  2. **缺 listing 数据不可判**：调用方传入市场上市窗口（`market.stocks`）时，
//     逐票必须能对上 `listed_on` / `delisted_on`；缺行、上市日未知、与登记
//     窗口不一致都标 `unavailable` 并**不进** symbols，绝不默认放行。
//     传 nil map = 只做纯 spec 解析（仅供不接库的单元测试；HTTP 面恒传库内窗口）。
//  3. **退市后不伪造成交**：`as_of > delisted_on` 的票标 `delisted` 并剔除；
//     退市日当天仍算在市（与 `market.stocks` / core `ListingWindow` 的闭区间
//     口径一致）。

import (
	"fmt"
	"sort"
	"time"

	research "github.com/ruoxizhnya/tellurion-contracts/research"
)

// MemberStatus 是一只票在 as_of 时点的解析状态。
type MemberStatus string

const (
	// MemberIncluded：as_of ∈ [listed_on, delisted_on]（退市日当天仍算在市）。
	MemberIncluded MemberStatus = "included"
	// MemberNotYetListed：as_of < listed_on；已知未上市，不是缺数据。
	MemberNotYetListed MemberStatus = "not_yet_listed"
	// MemberDelisted：as_of > delisted_on；已退市，不得再产生成交。
	MemberDelisted MemberStatus = "delisted"
	// MemberUnavailable：缺 listing 数据 / 与市场窗口不一致，无法判定。
	MemberUnavailable MemberStatus = "unavailable"
)

// ResolutionStatus 是整份解析的结论档。
type ResolutionStatus string

const (
	// ResolutionOK：所有成员都可根据登记窗口判定（无论是否入选）。
	ResolutionOK ResolutionStatus = "ok"
	// ResolutionIncomplete：至少一只票不可判；调用方必须按「不可判」处理，
	// 不得把缺失票当成空票池或默认放行。
	ResolutionIncomplete ResolutionStatus = "incomplete"
)

// MarketWindow 是 `market.stocks` 的一只票的上市窗口（resolved 时传入）。
//
// ListDate 零值 = 上市日未知（NULL）；DelistDate == nil = 尚未退市。
// 两者都是**有意义**的状态，不折成 1970 / 空串。
type MarketWindow struct {
	Symbol     string
	ListDate   time.Time
	DelistDate *time.Time
}

// MemberResolution 是逐票解析结果。
type MemberResolution struct {
	Symbol            string       `json:"symbol"`
	Status            MemberStatus `json:"status"`
	Included          bool         `json:"included"`
	InclusionReason   string       `json:"inclusion_reason"`
	SourceRef         string       `json:"source_ref"`
	ListedOn          string       `json:"listed_on"`
	DelistedOn        *string      `json:"delisted_on"`
	UnavailableReason string       `json:"unavailable_reason,omitempty"`
}

// Resolution 是 `POST .../resolve` 的响应体。
//
// 它回显登记身份的三个坐标（id / version / content_hash）与三态研究口径；
// `PITEligible` 恒为 false —— 这是字段而不是旁注，消费者不必去猜。
type Resolution struct {
	UniverseID          string             `json:"universe_id"`
	Version             string             `json:"version"`
	ContentHash         string             `json:"content_hash"`
	AsOf                string             `json:"as_of"`
	EffectiveStart      string             `json:"effective_start"`
	EffectiveEnd        string             `json:"effective_end"`
	MembershipRule      string             `json:"membership_rule"`
	PITAssertion        string             `json:"pit_assertion"`
	PITEligible         bool               `json:"pit_eligible"`
	RegistrationMode    string             `json:"registration_mode"`
	EvidenceEligibility string             `json:"evidence_eligibility"`
	Status              ResolutionStatus   `json:"status"`
	Symbols             []string           `json:"symbols"`
	Members             []MemberResolution `json:"members"`
	UnavailableCount    int                `json:"unavailable_count"`
}

// Resolve 解析一条已登记 UniverseSpec 在 asOf 当日的成员。
//
// windows == nil 表示不接市场窗口（纯 spec 解析，仅供单元测试）。
// windows 非 nil（哪怕空 map）表示**必须**逐票对上市场窗口：缺行/未知上市日/
// 窗口不一致 ⇒ unavailable。生产路径（HTTP）恒传库内全市场窗口。
func Resolve(cs CanonicalSpec, asOf time.Time, windows map[string]MarketWindow) (Resolution, error) {
	if asOf.IsZero() {
		return Resolution{}, fmt.Errorf("%w: as_of is zero", ErrInvalidAsOf)
	}
	asOfDate := dayUTC(asOf)
	start, err := time.Parse("2006-01-02", cs.Spec.EffectiveStart)
	if err != nil {
		return Resolution{}, fmt.Errorf("%w: effective_start: %v", ErrInvalidSpec, err)
	}
	end, err := time.Parse("2006-01-02", cs.Spec.EffectiveEnd)
	if err != nil {
		return Resolution{}, fmt.Errorf("%w: effective_end: %v", ErrInvalidSpec, err)
	}
	if asOfDate.Before(start) || asOfDate.After(end) {
		return Resolution{}, fmt.Errorf("%w: as_of %s not in [%s, %s]",
			ErrAsOfOutOfRange, asOfDate.Format("2006-01-02"), cs.Spec.EffectiveStart, cs.Spec.EffectiveEnd)
	}

	members := append([]research.UniverseMember(nil), cs.Spec.Members...)
	sort.SliceStable(members, func(i, j int) bool { return members[i].Symbol < members[j].Symbol })

	res := Resolution{
		UniverseID:          cs.Spec.UniverseID,
		Version:             cs.Spec.Version,
		ContentHash:         cs.Hash,
		AsOf:                asOfDate.Format("2006-01-02"),
		EffectiveStart:      cs.Spec.EffectiveStart,
		EffectiveEnd:        cs.Spec.EffectiveEnd,
		MembershipRule:      string(cs.Spec.MembershipRule),
		PITAssertion:        string(cs.Spec.PITAssertion),
		PITEligible:         false,
		RegistrationMode:    string(cs.Spec.RegistrationMode),
		EvidenceEligibility: string(cs.Spec.EvidenceEligibility),
		Status:              ResolutionOK,
		Symbols:             make([]string, 0, len(members)),
		Members:             make([]MemberResolution, 0, len(members)),
	}
	for _, m := range members {
		mr, err := resolveMember(m, asOfDate, windows)
		if err != nil {
			return Resolution{}, err
		}
		if mr.Status == MemberUnavailable {
			res.Status = ResolutionIncomplete
			res.UnavailableCount++
		}
		if mr.Included {
			res.Symbols = append(res.Symbols, m.Symbol)
		}
		res.Members = append(res.Members, mr)
	}
	return res, nil
}

// resolveMember 解析单票。windows == nil 时只走 spec 窗口。
func resolveMember(m research.UniverseMember, asOf time.Time, windows map[string]MarketWindow) (MemberResolution, error) {
	listed, err := time.Parse("2006-01-02", m.ListedOn)
	if err != nil {
		return MemberResolution{}, fmt.Errorf("%w: members[%s].listed_on: %v", ErrInvalidSpec, m.Symbol, err)
	}
	var delisted *time.Time
	if m.DelistedOn != nil {
		t, err := time.Parse("2006-01-02", *m.DelistedOn)
		if err != nil {
			return MemberResolution{}, fmt.Errorf("%w: members[%s].delisted_on: %v", ErrInvalidSpec, m.Symbol, err)
		}
		delisted = &t
	}

	out := MemberResolution{
		Symbol:          m.Symbol,
		InclusionReason: m.InclusionReason,
		SourceRef:       m.SourceRef,
		ListedOn:        m.ListedOn,
		DelistedOn:      m.DelistedOn,
	}

	if windows != nil {
		if reason, unavailable := checkMarketWindow(m, listed, delisted, windows); unavailable {
			out.Status = MemberUnavailable
			out.UnavailableReason = reason
			return out, nil
		}
	}

	switch {
	case asOf.Before(listed):
		out.Status = MemberNotYetListed
	case delisted != nil && asOf.After(*delisted):
		out.Status = MemberDelisted
	default:
		out.Status = MemberIncluded
		out.Included = true
	}
	return out, nil
}

// checkMarketWindow 要求登记窗口能被市场数据**逐项确认**；任何不确认都不可判。
//
// 为什么不做「市场缺行就按 spec 放行」：那等于把登记者的断言当成比市场数据
// 更权威的 listing 事实，退市/上市日一错就会让 as_of 解析悄悄多出/少掉票。
func checkMarketWindow(m research.UniverseMember, listed time.Time, delisted *time.Time, windows map[string]MarketWindow) (string, bool) {
	win, ok := windows[m.Symbol]
	if !ok {
		return "no listing window for symbol in market.stocks", true
	}
	if win.ListDate.IsZero() {
		return "market listing date is unknown (list_date is NULL)", true
	}
	if !sameDate(win.ListDate, listed) {
		return fmt.Sprintf("market list_date %s disagrees with spec listed_on %s",
			dayUTC(win.ListDate).Format("2006-01-02"), m.ListedOn), true
	}
	if delisted == nil {
		if win.DelistDate != nil {
			return fmt.Sprintf("market records delist_date %s but spec says still listed",
				dayUTC(*win.DelistDate).Format("2006-01-02")), true
		}
		return "", false
	}
	if win.DelistDate == nil {
		return "market delisting date is missing", true
	}
	if !sameDate(*win.DelistDate, *delisted) {
		return fmt.Sprintf("market delist_date %s disagrees with spec delisted_on %s",
			dayUTC(*win.DelistDate).Format("2006-01-02"), *m.DelistedOn), true
	}
	return "", false
}

// dayUTC 把时间折成 UTC 当日零点（库里的 DATE 列不带时区语义）。
func dayUTC(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

// sameDate 比较两个 DATE 值的日历日。
func sameDate(a, b time.Time) bool {
	return dayUTC(a).Equal(dayUTC(b))
}
