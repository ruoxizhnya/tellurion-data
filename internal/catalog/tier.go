package catalog

// 数据分层（V-05.P2，`I-V05.P2`）：P0 价量/交易状态 → P1 财务/估值 →
// P2 宏观/情绪 → P3 外盘/衍生品 → P4 另类。
//
// 分层回答的是「这一类数据凭什么占用采集与维护预算」：排序依据是边际贡献，
// 不是清单顺序（vision §V-05「按边际贡献排序，不按清单顺序铺开」）。
//
// 两条硬规则：
//  1. **分层缺失默认 P4**：目录里没声明分层的键（含未来新增、尚未登记分层的
//     资产）一律按 P4 处理，而不是「不限制」——默认放行等于分层不存在；
//  2. **P3/P4 不参与生产**：生产准入只看 P0~P2；P3（外盘/衍生品）与 P4（另类）
//     可以采集、可以研究，但不得直接进生产特征，除非边际贡献评估（V-05.P3）
//     给出升级依据。
//
// 分层与覆盖状态是两件事：一个资产可以「已接入但只在 P3」（如境外日线），
// 也可以「未接入且计划 P1」（如两融）。覆盖说现状，分层说预算优先级。

import (
	"errors"
	"fmt"
	"sort"
)

// Tier 是分层取值。空值不是合法分层（`Valid` 返回 false）。
type Tier string

const (
	// TierP0 是价量与交易状态（日线/分钟线/快照/主数据与日历），生产必备。
	TierP0 Tier = "P0"
	// TierP1 是财务与估值（财报/每日估值/分红/成分/两融与解禁质押）。
	TierP1 Tier = "P1"
	// TierP2 是宏观与情绪（宏观序列与日历/板块/龙虎榜/公告新闻热搜/资金流）。
	TierP2 Tier = "P2"
	// TierP3 是外盘与衍生品（境外日线/汇率/美债/期权/可转债/国债期货）。
	TierP3 Tier = "P3"
	// TierP4 是另类与分层缺失的默认值（治理名单等边际贡献未证的数据）。
	TierP4 Tier = "P4"
)

// knownTiers 是分层从高到低的登记顺序（渲染与校验共用，保证可复现）。
var knownTiers = []Tier{TierP0, TierP1, TierP2, TierP3, TierP4}

// defaultTier 是「分层缺失」时的默认值（见文件头规则 1）。
const defaultTier = TierP4

// ErrInvalidTier 是分层字符串不是 P0~P4（空值也在此列）。
var ErrInvalidTier = errors.New("catalog: invalid data tier")

// KnownTiers 返回分层清单（拷贝，从 P0 到 P4）。
func KnownTiers() []Tier { return append([]Tier(nil), knownTiers...) }

// Valid 判定分层是否合法（空值与 P5 一类都非法）。
func (t Tier) Valid() bool {
	for _, k := range knownTiers {
		if t == k {
			return true
		}
	}
	return false
}

// ParseTier 把分层字符串解析成 Tier。
//
// 严格匹配（`p0` / `P00` / 空串都拒）：分层的用途是准入判定，大小写宽容
// 只会让「配置里写了 p0 却被当成 P4」这类错配悄悄发生。
func ParseTier(s string) (Tier, error) {
	t := Tier(s)
	if !t.Valid() {
		return "", fmt.Errorf("%w: %q（合法值：P0/P1/P2/P3/P4）", ErrInvalidTier, s)
	}
	return t, nil
}

// productionTop 是生产准入允许的最高分层（含）。
const productionTop = TierP2

// TierPolicy 是「资产键 → 分层」的登记表。
//
// 单独成形（而不是直接读一个包级 map）是为了让登记的校验可测：写错分层值、
// 给未登记的资产分层，都必须在登记时红，而不是等到准入判定时才发现。
type TierPolicy struct {
	byKey map[string]Tier
}

// NewTierPolicy 校验并登记分层：值不合法或键不在目录里即整体失败。
func NewTierPolicy(assignments map[string]string) (*TierPolicy, error) {
	p := &TierPolicy{byKey: make(map[string]Tier, len(assignments))}
	keys := make([]string, 0, len(assignments))
	for k := range assignments {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if err := defaultRegistry.EnsureRegistered(k); err != nil {
			return nil, err
		}
		t, err := ParseTier(assignments[k])
		if err != nil {
			return nil, fmt.Errorf("%w（资产 %s）", err, k)
		}
		p.byKey[k] = t
	}
	return p, nil
}

// TierOf 返回资产键的分层；未声明一律默认 P4（文件头规则 1）。
func (p *TierPolicy) TierOf(key string) Tier {
	if t, ok := p.byKey[key]; ok {
		return t
	}
	return defaultTier
}

// Declared 判定某键是否有显式分层（用于区分「显式 P4」与「缺省 P4」）。
func (p *TierPolicy) Declared(key string) bool {
	_, ok := p.byKey[key]
	return ok
}

// MissingTierDeclarations 返回给定键里没有显式分层的那些（排序）。
//
// 目录里的每个资产都应当显式分层：靠「缺省 P4」兜底会让一条漏登记看起来
// 像「已评估为另类」，两者对预算的处置完全不同。
func (p *TierPolicy) MissingTierDeclarations(keys []string) []string {
	var missing []string
	for _, k := range keys {
		if !p.Declared(k) {
			missing = append(missing, k)
		}
	}
	sort.Strings(missing)
	return missing
}

// tierAssignments 是 24 项目录的显式分层。
//
// 口径（V-05.P2 原意）：P0 价量/交易状态、P1 财务/估值、P2 宏观/情绪、
// P3 外盘/衍生品、P4 另类。未接入的计划项按其数据属性分层（两融/解禁质押
// 归 P1，ETF 份额归 P1，宏观日历归 P2，汇率/美债/VIX 与三个衍生品归 P3，
// 治理名单归 P4），这样「先补哪一类」可以直接按层读出来。
var tierAssignments = map[string]string{
	// P0 价量与交易状态
	"ohlcv_daily":      string(TierP0),
	"ohlcv_minute":     string(TierP0),
	"realtime_quote":   string(TierP0),
	"reference_master": string(TierP0),
	// P1 财务与估值
	"fundamental":          string(TierP1),
	"daily_basic":          string(TierP1),
	"dividends_splits":     string(TierP1),
	"index_constituents":   string(TierP1),
	"etf_shares":           string(TierP1),
	"margin_trading":       string(TierP1),
	"unlock_pledge_change": string(TierP1),
	// P2 宏观与情绪
	"macro_series":           string(TierP2),
	"macro_calendar":         string(TierP2),
	"sector_snapshot":        string(TierP2),
	"top_list_limit_up":      string(TierP2),
	"announcements_news_hot": string(TierP2),
	"capital_flow":           string(TierP2),
	// P3 外盘与衍生品
	"global_ohlcv":        string(TierP3),
	"fx_cnh":              string(TierP3),
	"offshore_rates_risk": string(TierP3),
	"options_iv":          string(TierP3),
	"convertible_bonds":   string(TierP3),
	"treasury_futures":    string(TierP3),
	// P4 另类
	"governance_blacklist": string(TierP4),
}

// defaultTierPolicy 是内置分层表（登记一次，只读）。
var defaultTierPolicy = mustTierPolicy()

// mustTierPolicy 构造内置分层表；失败只可能是编译期常量表被改坏。
func mustTierPolicy() *TierPolicy {
	p, err := NewTierPolicy(tierAssignments)
	if err != nil {
		panic(fmt.Sprintf("catalog: 内置分层表不合格: %v", err))
	}
	return p
}

// TierOf 返回资产键的分层（未声明默认 P4）。
func TierOf(key string) Tier { return defaultTierPolicy.TierOf(key) }

// Tier 返回目录行所属分层。
func (e Entry) Tier() Tier { return TierOf(e.Key) }

// ProductionEligible 判定该资产能否进生产特征：只有 P0~P2 允许。
//
// P3/P4 不是「待定」而是「不允许」：未接入的 P3 项即使将来接上，也要先过
// 边际贡献评估（V-05.P3）才谈准入。
func (e Entry) ProductionEligible() bool {
	for _, k := range knownTiers {
		if e.Tier() == k {
			return tierRank(k) <= tierRank(productionTop)
		}
	}
	return false
}

// tierRank 返回分层从高到低的序（P0=0 … P4=4，未知=5）。
func tierRank(t Tier) int {
	for i, k := range knownTiers {
		if t == k {
			return i
		}
	}
	return len(knownTiers)
}
