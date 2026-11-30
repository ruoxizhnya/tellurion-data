// Package catalog 是「数据目录」的领域规则（V-05.P1，`I-V05.P1`）。
//
// 存在的理由：数据类今天散在 `internal/ingest/declarations_*.go`（connector 的
// 时间语义与频率声明）与 `internal/schema/market.go`（落库形状）两处，谁也回答
// 不了「我们已经接了哪 24 类数据、哪一类没有接、缺口原因与计划批次是什么」。
// 目录把这两侧登记成一张可 diff 的矩阵，并给出**准入判定**：没登记的数据
// 不得进入特征层（`EnsureRegistered`）。
//
// 24 项的构成口径（设计未逐条枚举，本包按「可取证」原则落地）：
//   - 已接入项 = 现网真实存在的 wire 数据类型（`dataprotocol.DataType*`）或
//     `market.*` 表，字段列取自 `internal/schema/market.go` 与
//     `internal/ingest/declarations_*.go`，不臆造列名；
//   - 未接入项 = 设计文档点名的缺口：V-16.P2（两融/解禁质押/ETF 份额/宏观日历）、
//     V-16.P3（期权/可转债/国债期货）、V-31.P1（治理名单）、V-32.P1（汇率/美债/A50/VIX）。
//     这些项的九列一律显式写「未接入」，并给出缺口原因与计划批次，不留空单元格。
//   - 六维归属：股票自身与微结构、财务与基本面、国内宏观/产业链/情绪、
//     外盘/汇率/亚太、衍生品/制度红利/内部镜像、审计与失效环境闭环。
//
// 本包只登记元数据：不取数、不改 connector、不建表、不做因子计算。
package catalog

import (
	"encoding/csv"
	"errors"
	"fmt"
	"sort"
	"strings"
)

// Unregistered 是「这一列没有对应能力」的显式占位值。
//
// 目录里缺项**必须写它**，不允许留空：空单元格与「值为空」不可区分，而
// 「未接入」是能被门禁与评审逐行 diff 的事实。
const Unregistered = "未接入"

// RequiredAssetCount 是 V-05.P1 要求的 24 项（少一项即矩阵不完整）。
const RequiredAssetCount = 24

// Dimension 是六维数据归属（`docs/design/v2-0-vision-register.md` §V-05）。
type Dimension string

const (
	// DimEquityMicro 是股票自身与微结构（价量、快照、交易状态、资金流）。
	DimEquityMicro Dimension = "股票自身与微结构"
	// DimFundamental 是财务与基本面（财报、估值、分红、指数成分）。
	DimFundamental Dimension = "财务与基本面"
	// DimDomesticMacro 是国内宏观/产业链/情绪。
	DimDomesticMacro Dimension = "国内宏观/产业链/情绪"
	// DimOffshore 是外盘/汇率/亚太。
	DimOffshore Dimension = "外盘/汇率/亚太"
	// DimDerivative 是衍生品/制度红利/内部镜像。
	DimDerivative Dimension = "衍生品/制度红利/内部镜像"
	// DimAuditLoop 是审计与失效环境闭环。
	DimAuditLoop Dimension = "审计与失效环境闭环"
)

// knownDimensions 是六维的登记顺序（渲染 CSV 与校验都按它，保证可复现）。
var knownDimensions = []Dimension{
	DimEquityMicro,
	DimFundamental,
	DimDomesticMacro,
	DimOffshore,
	DimDerivative,
	DimAuditLoop,
}

// KnownDimensions 返回六维清单（拷贝）。
func KnownDimensions() []Dimension {
	return append([]Dimension(nil), knownDimensions...)
}

// Valid 判定维度是否是六维之一。
func (d Dimension) Valid() bool {
	for _, k := range knownDimensions {
		if d == k {
			return true
		}
	}
	return false
}

// Coverage 是覆盖状态三态（vision §V-05：「已接入 / 部分 / 未接入」）。
type Coverage string

const (
	// CoverageCovered 表示数据已入库且读面可用。
	CoverageCovered Coverage = "已接入"
	// CoveragePartial 表示部分字段或部分标的已接入，缺口写在 Gap 列。
	CoveragePartial Coverage = "部分接入"
	// CoverageMissing 表示整类数据尚未接入。
	CoverageMissing Coverage = "未接入"
)

// Valid 判定覆盖状态是否是三态之一。
func (c Coverage) Valid() bool {
	switch c {
	case CoverageCovered, CoveragePartial, CoverageMissing:
		return true
	}
	return false
}

// Entry 是目录的一行。
//
// 前九个字段是设计 `I-V05.P1` 点名的九列（维度/字段/频率/时点/存储/PIT/
// owner/成本/SLO），顺序固定；Coverage/Gap/Batch 是 vision §V-05 要求的
// 「已接入 / 部分 / 未接入、缺口原因、计划批次」三列 —— 它们不替代九列，
// 只让「缺什么、谁补、哪批补」可查。
type Entry struct {
	// Key 是稳定资产键（snake_case），跨仓引用与准入判定都用它。
	Key string
	// Name 是给人看的资产名。
	Name string
	// Dimension 是九列之一：六维归属。
	Dimension Dimension
	// Fields 是九列之一：字段清单（未接入时写 Unregistered）。
	Fields string
	// Frequency 是九列之一：获取频率。
	Frequency string
	// Timing 是九列之一：执行时点。
	Timing string
	// Storage 是九列之一：存储落点（表名或同步腿）。
	Storage string
	// PIT 是九列之一：PIT 可见性口径。
	PIT string
	// Owner 是九列之一：责任 owner。
	Owner string
	// Cost 是九列之一：成本档（免费源/付费源/内部维护）。
	Cost string
	// SLO 是九列之一：质量与延迟 SLO。
	SLO string
	// Coverage 是覆盖状态。
	Coverage Coverage
	// Gap 是缺口原因；已接入项写「无」。
	Gap string
	// Batch 是计划批次与任务单号；已接入项写「—」。
	Batch string
}

// NineColumns 返回九列的取值，顺序与设计一致。校验与 CSV 渲染共用一份。
func (e Entry) NineColumns() [9]string {
	return [9]string{
		string(e.Dimension), e.Fields, e.Frequency, e.Timing,
		e.Storage, e.PIT, e.Owner, e.Cost, e.SLO,
	}
}

// Validate 校验一行是否「可登记」：键与名非空、维度与覆盖状态合法、
// 九列无空值、缺口与批次对未覆盖项必须写实。
func (e Entry) Validate() error {
	if strings.TrimSpace(e.Key) == "" {
		return fmt.Errorf("%w: %q 缺 Key", ErrIncompleteEntry, e.Name)
	}
	if strings.TrimSpace(e.Name) == "" {
		return fmt.Errorf("%w: %q 缺 Name", ErrIncompleteEntry, e.Key)
	}
	if !e.Dimension.Valid() {
		return fmt.Errorf("%w: %q 的维度 %q 不在六维内", ErrIncompleteEntry, e.Key, e.Dimension)
	}
	if !e.Coverage.Valid() {
		return fmt.Errorf("%w: %q 的覆盖状态 %q 不是已接入/部分接入/未接入", ErrIncompleteEntry, e.Key, e.Coverage)
	}
	for i, v := range e.NineColumns() {
		if strings.TrimSpace(v) == "" {
			return fmt.Errorf("%w: %q 的第 %d 列（九列之一）为空", ErrIncompleteEntry, e.Key, i+1)
		}
	}
	if strings.TrimSpace(e.Gap) == "" {
		return fmt.Errorf("%w: %q 缺缺口列（已接入写「无」）", ErrIncompleteEntry, e.Key)
	}
	if strings.TrimSpace(e.Batch) == "" {
		return fmt.Errorf("%w: %q 缺计划批次列（已接入写「—」）", ErrIncompleteEntry, e.Key)
	}
	if e.Coverage == CoverageMissing && e.Fields != Unregistered {
		return fmt.Errorf("%w: %q 标了未接入但字段列不是 %q", ErrIncompleteEntry, e.Key, Unregistered)
	}
	return nil
}

// 目录错误哨兵。errors.Is 分诊：
// duplicate = 同一键登记两次；incomplete = 一行不合格；
// unregistered = 拿未登记的键进特征层。
var (
	// ErrDuplicateAsset 是同一资产键登记两次（后者不覆盖前者）。
	ErrDuplicateAsset = errors.New("catalog: duplicate data asset key")
	// ErrIncompleteEntry 是目录行缺列或状态非法。
	ErrIncompleteEntry = errors.New("catalog: catalog entry is incomplete")
	// ErrUnregistered 是未登记的数据资产试图进入特征层。
	ErrUnregistered = errors.New("catalog: data asset is not registered in the catalog")
)

// Registry 是目录表。构造后只读，并发安全。
type Registry struct {
	byKey map[string]Entry
	order []string // 按 Dimension 顺序 + 键排序，保证 CSV 可 diff
}

// NewRegistry 校验并登记目录行：任一行不合格或键重复即整体失败
// （不跳过 —— 只落一半的目录会让「未登记」判定失真）。
func NewRegistry(entries []Entry) (*Registry, error) {
	r := &Registry{byKey: make(map[string]Entry, len(entries))}
	for _, e := range entries {
		if err := e.Validate(); err != nil {
			return nil, err
		}
		if _, dup := r.byKey[e.Key]; dup {
			return nil, fmt.Errorf("%w: %s", ErrDuplicateAsset, e.Key)
		}
		r.byKey[e.Key] = e
		r.order = append(r.order, e.Key)
	}
	if len(r.byKey) != RequiredAssetCount {
		return nil, fmt.Errorf("%w: 目录条目 %d 项，设计要求 %d 项",
			ErrIncompleteEntry, len(r.byKey), RequiredAssetCount)
	}
	sort.Slice(r.order, func(i, j int) bool {
		a, b := r.byKey[r.order[i]], r.byKey[r.order[j]]
		if a.Dimension != b.Dimension {
			return dimensionRank(a.Dimension) < dimensionRank(b.Dimension)
		}
		return a.Key < b.Key
	})
	return r, nil
}

// dimensionRank 返回维度在六维里的序号（未知维度排最后）。
func dimensionRank(d Dimension) int {
	for i, k := range knownDimensions {
		if d == k {
			return i
		}
	}
	return len(knownDimensions)
}

// Len 返回目录条目数。
func (r *Registry) Len() int { return len(r.byKey) }

// Keys 返回按渲染顺序排列的资产键（拷贝）。
func (r *Registry) Keys() []string { return append([]string(nil), r.order...) }

// Entries 返回按渲染顺序排列的目录行（拷贝）。
func (r *Registry) Entries() []Entry {
	out := make([]Entry, 0, len(r.order))
	for _, k := range r.order {
		out = append(out, r.byKey[k])
	}
	return out
}

// Lookup 按键取目录行。
func (r *Registry) Lookup(key string) (Entry, bool) {
	e, ok := r.byKey[key]
	return e, ok
}

// EnsureRegistered 是「未登记数据拒绝进特征」的入口判定。
//
// 返回 nil 只代表该键在目录里；要不要用（分层、SLO、成本）由调用方按
// `Entry` 的其余列判定。未登记一律 `ErrUnregistered`，不给默认放行。
func (r *Registry) EnsureRegistered(key string) error {
	if _, ok := r.byKey[strings.TrimSpace(key)]; !ok {
		return fmt.Errorf("%w: %q（先登记到 internal/catalog 再进特征）", ErrUnregistered, key)
	}
	return nil
}

// csvHeader 是矩阵的列头，顺序固定：先九列，再覆盖/缺口/批次。
var csvHeader = []string{
	"资产ID", "资产", "维度", "字段", "频率", "时点", "存储", "PIT", "owner", "成本", "SLO",
	"覆盖", "缺口原因", "计划批次",
}

// CSV 渲染覆盖矩阵（表头 + 每行一项）。输出不含时间戳与路径，可逐字节 diff。
func (r *Registry) CSV() string {
	var b strings.Builder
	w := csv.NewWriter(&b)
	_ = w.Write(csvHeader)
	for _, e := range r.Entries() {
		_ = w.Write([]string{
			e.Key, e.Name, string(e.Dimension), e.Fields, e.Frequency, e.Timing,
			e.Storage, e.PIT, e.Owner, e.Cost, e.SLO,
			string(e.Coverage), e.Gap, e.Batch,
		})
	}
	w.Flush()
	return b.String()
}

// DefaultRegistry 返回内置的 24 项目录。
//
// 失败只可能是编译期常量表被改坏（键重复/缺列/条目数不是 24），
// 属于开发期错误，所以直接 panic 而不是让调用方到处处理不可能错误。
func DefaultRegistry() *Registry {
	r, err := NewRegistry(Entries())
	if err != nil {
		panic(fmt.Sprintf("catalog: 内置目录表不合格: %v", err))
	}
	return r
}

// defaultRegistry 是包级准入判定用的单例（构造一次，只读）。
var defaultRegistry = DefaultRegistry()

// EnsureRegistered 是包级便捷入口：未登记的数据资产拒绝进特征。
func EnsureRegistered(key string) error { return defaultRegistry.EnsureRegistered(key) }

// Lookup 是包级便捷查询。
func Lookup(key string) (Entry, bool) { return defaultRegistry.Lookup(key) }

// Entries 是 24 项目录表本体。
//
// 取值纪律：已接入项的字段/存储/PIT/频率一律取自 `internal/schema/market.go`
// 与 `internal/ingest/declarations_*.go` 的实测形状；未接入项的九列写
// `Unregistered`，缺口原因与计划批次写设计文档里点名的来源，不写「待定」。
// 表格按维度分组书写（渲染时同维度再按键排序），便于评审逐维对表。
func Entries() []Entry {
	return []Entry{
		// —— 股票自身与微结构 ——
		{
			Key: "ohlcv_daily", Name: "A股日线（前复权）与复权基准",
			Dimension: DimEquityMicro,
			Fields:    "open、high、low、close、volume、turnover、trade_days；复权基准 base_date、base_factor、reason",
			Frequency: "日频",
			Timing:    "收盘后（15:00 后可取）",
			Storage:   "market.ohlcv_daily_qfq、market.adjust_baseline_changes",
			PIT:       "after_close：可见时间取 trade_date 收盘后锚点；复权基准变更只追加账本不回改历史",
			Owner:     "数据组",
			Cost:      "免费源（tushare、mootdx）",
			SLO:       "覆盖率≥99% 交易日、延迟≤当日 18:00",
			Coverage:  CoverageCovered,
			Gap:       "无",
			Batch:     "—",
		},
		{
			Key: "ohlcv_minute", Name: "A股分钟线",
			Dimension: DimEquityMicro,
			Fields:    "ts、open、high、low、close、volume、amount、source",
			Frequency: "1 分钟",
			Timing:    "交易时段分钟收线",
			Storage:   "market.ohlcv_minute",
			PIT:       "trade_time 快照时刻（分钟收线后可见）",
			Owner:     "数据组",
			Cost:      "免费源（mootdx）",
			SLO:       "覆盖率≥95% 标的×交易日、延迟≤1 交易日",
			Coverage:  CoverageCovered,
			Gap:       "无",
			Batch:     "—",
		},
		{
			Key: "realtime_quote", Name: "实时五档快照",
			Dimension: DimEquityMicro,
			Fields:    "price、open、high、low、last_close、volume、amount、买卖五档价量（bid1..5、ask1..5）",
			Frequency: "秒级快照",
			Timing:    "盘中实时",
			Storage:   "market.realtime_quote",
			PIT:       "trade_time 快照时刻（实时数据不可回填）",
			Owner:     "数据组",
			Cost:      "免费源（mootdx）",
			SLO:       "快照间隔≤3s、丢包率≤1%",
			Coverage:  CoverageCovered,
			Gap:       "无",
			Batch:     "—",
		},
		{
			Key: "reference_master", Name: "标的主数据与交易日历",
			Dimension: DimEquityMicro,
			Fields:    "symbol、name、exchange、industry、list_date、delist_date、status；trade_date、is_trading_day、exchange",
			Frequency: "日频＋事件",
			Timing:    "每交易日盘前＋上市变更日",
			Storage:   "market.stocks、market.trading_calendar",
			PIT:       "as-of：list_date/delist_date 界定可交易区间；日历主键只有 trade_date，不按最近写入来源漂移",
			Owner:     "数据组",
			Cost:      "免费源＋内部维护",
			SLO:       "交易日历覆盖≥10 年、主数据日更、退市当日标记",
			Coverage:  CoverageCovered,
			Gap:       "无",
			Batch:     "—",
		},
		{
			Key: "capital_flow", Name: "个股资金流",
			Dimension: DimEquityMicro,
			Fields:    "main_net、main_buy_amount、main_sell_amount、super_net、large_net、medium_net、small_net、main_net_ratio、retail_net、retail_net_ratio",
			Frequency: "日频",
			Timing:    "收盘后",
			Storage:   "market.capital_flow",
			PIT:       "after_close：trade_date 收盘后可见",
			Owner:     "数据组",
			Cost:      "免费源（eastmoney、tushare_moneyflow）",
			SLO:       "覆盖率≥95% 标的、延迟≤1 交易日",
			Coverage:  CoverageCovered,
			Gap:       "无",
			Batch:     "—",
		},
		{
			Key: "margin_trading", Name: "两融余额与担保",
			Dimension: DimEquityMicro,
			Fields:    Unregistered, Frequency: Unregistered, Timing: Unregistered,
			Storage: Unregistered, PIT: Unregistered, Owner: "数据组（待指派）",
			Cost: Unregistered, SLO: Unregistered,
			Coverage: CoverageMissing,
			Gap:      "无两融表与 connector 声明（V-16.P2 补项）",
			Batch:    "W5 · D-15（DATA-V2-W1-WIDTH-BACKFILL）",
		},
		{
			Key: "unlock_pledge_change", Name: "解禁、增减持与质押",
			Dimension: DimEquityMicro,
			Fields:    Unregistered, Frequency: Unregistered, Timing: Unregistered,
			Storage: Unregistered, PIT: Unregistered, Owner: "数据组（待指派）",
			Cost: Unregistered, SLO: Unregistered,
			Coverage: CoverageMissing,
			Gap:      "无解禁/增减持/质押结构化表，公告仅标题级（V-16.P2 补项）",
			Batch:    "W5 · D-15（DATA-V2-W1-WIDTH-BACKFILL）",
		},

		// —— 财务与基本面 ——
		{
			Key: "fundamental", Name: "财报三表与财务指标",
			Dimension: DimFundamental,
			Fields:    "ann_date、end_date、available_date；pe、pb、ps、roe、roa、debt_to_equity、gross_margin、net_margin、revenue、net_profit、total_assets、total_liab",
			Frequency: "事件（报告期）",
			Timing:    "披露日",
			Storage:   "market.stock_fundamentals",
			PIT:       "visible_on_announcement_day：锚点 ann_date；available_date=COALESCE(ann_date、trade_date)",
			Owner:     "数据组",
			Cost:      "免费源（tushare）",
			SLO:       "覆盖率≥95% 上市公司、披露后 T+1 入库",
			Coverage:  CoverageCovered,
			Gap:       "无",
			Batch:     "—",
		},
		{
			Key: "daily_basic", Name: "每日估值指标",
			Dimension: DimFundamental,
			Fields:    "pe、pe_ttm、pb、ps、ps_ttm、dv_ratio、total_mv、circ_mv",
			Frequency: "日频截面",
			Timing:    "收盘后",
			Storage:   "market.daily_basic",
			PIT:       "trade_date 收盘后截面值（本表无 ann_date，不混财报锚点）",
			Owner:     "数据组",
			Cost:      "免费源（tushare_daily_basic）",
			SLO:       "覆盖率≥95% 标的、延迟≤1 交易日",
			Coverage:  CoverageCovered,
			Gap:       "无",
			Batch:     "—",
		},
		{
			Key: "dividends_splits", Name: "分红与拆股",
			Dimension: DimFundamental,
			Fields:    "ann_date、rec_date、pay_date、div_amt、stk_div、stk_ratio、cash_ratio；stk_div_ratio、cash_div_ratio",
			Frequency: "事件",
			Timing:    "公告日",
			Storage:   "market.dividends、market.splits",
			PIT:       "ann_date 公告日；与 adjust_baseline 复权基准账本对账",
			Owner:     "数据组",
			Cost:      "免费源（tushare）",
			SLO:       "事件当日入库、与复权基准差异可解释",
			Coverage:  CoverageCovered,
			Gap:       "无",
			Batch:     "—",
		},
		{
			Key: "index_constituents", Name: "指数成分（as-of）",
			Dimension: DimFundamental,
			Fields:    "index_code、symbol、in_date、out_date、weight",
			Frequency: "事件（指数调整日）",
			Timing:    "调整生效日",
			Storage:   "market.index_constituents",
			PIT:       "as-of：in_date/out_date 区间，禁止用当前成分回测历史",
			Owner:     "数据组",
			Cost:      "免费源（tushare）",
			SLO:       "调整日 T+1 入库、区间无重叠",
			Coverage:  CoverageCovered,
			Gap:       "无",
			Batch:     "—",
		},
		{
			Key: "etf_shares", Name: "ETF 份额",
			Dimension: DimFundamental,
			Fields:    Unregistered, Frequency: Unregistered, Timing: Unregistered,
			Storage: Unregistered, PIT: Unregistered, Owner: "数据组（待指派）",
			Cost: Unregistered, SLO: Unregistered,
			Coverage: CoverageMissing,
			Gap:      "无 ETF 份额表与 connector 声明（V-16.P2 补项）",
			Batch:    "W5 · D-15（DATA-V2-W1-WIDTH-BACKFILL）",
		},

		// —— 国内宏观/产业链/情绪 ——
		{
			Key: "macro_series", Name: "国内宏观序列",
			Dimension: DimDomesticMacro,
			Fields:    "as_of、obs_date、指标列（GDP、CPI、PPI、PMI、M2 等）",
			Frequency: "月频/季频（发布驱动）",
			Timing:    "官方发布日",
			Storage:   "quant.macro_series（B 集同步腿）",
			PIT:       "visible_on_announcement_day：锚点取 as_of（导入时刻）而非 obs_date",
			Owner:     "数据组",
			Cost:      "免费源（tushare_macro）",
			SLO:       "关键指标覆盖率≥90%、发布后 T+1 入库",
			Coverage:  CoverageCovered,
			Gap:       "无",
			Batch:     "—",
		},
		{
			Key: "macro_calendar", Name: "宏观发布日历",
			Dimension: DimDomesticMacro,
			Fields:    Unregistered, Frequency: Unregistered, Timing: Unregistered,
			Storage: Unregistered, PIT: Unregistered, Owner: "数据组（待指派）",
			Cost: Unregistered, SLO: Unregistered,
			Coverage: CoverageMissing,
			Gap:      "无宏观发布日历表与声明（V-16.P2 补项）",
			Batch:    "W5 · D-15（DATA-V2-W1-WIDTH-BACKFILL）",
		},
		{
			Key: "sector_snapshot", Name: "板块快照与个股板块映射",
			Dimension: DimDomesticMacro,
			Fields:    "sector_code、sector_name、category、trade_date、change_pct、leading_symbol；映射 symbol、sector_code",
			Frequency: "日频",
			Timing:    "收盘后",
			Storage:   "market.sectors、market.stock_sector_map",
			PIT:       "trade_date 收盘后可见；个股映射按写入时刻 as-of",
			Owner:     "数据组",
			Cost:      "免费源（eastmoney_sectors）",
			SLO:       "板块覆盖率≥90%、延迟≤1 交易日",
			Coverage:  CoverageCovered,
			Gap:       "无",
			Batch:     "—",
		},
		{
			Key: "top_list_limit_up", Name: "龙虎榜与涨停池",
			Dimension: DimDomesticMacro,
			Fields:    "top_list：net_buy、buy_amount、sell_amount、reason；limit_up_pool：limit_price、first_time、last_time、limit_times、continuous",
			Frequency: "日频",
			Timing:    "收盘后",
			Storage:   "market.top_list、market.limit_up_pool",
			PIT:       "after_close：trade_date 收盘后可见",
			Owner:     "数据组",
			Cost:      "免费源（eastmoney_toplist）",
			SLO:       "交易日覆盖率≥99%、延迟≤当日 20:00",
			Coverage:  CoverageCovered,
			Gap:       "无",
			Batch:     "—",
		},
		{
			Key: "announcements_news_hot", Name: "公告、新闻与热搜情绪",
			Dimension: DimDomesticMacro,
			Fields:    "公告 ann_id、ann_title、ann_time、ann_type；新闻 news_id、title、publish_time；热搜 rank、keyword、snapshot_time、heat",
			Frequency: "事件＋快照",
			Timing:    "发布即入",
			Storage:   "market.announcements、market.news、market.hot_search",
			PIT:       "ann_time/publish_time/snapshot_time 发布时刻；不做事后回填",
			Owner:     "数据组",
			Cost:      "免费源（juchao、eastmoney、xueqiu）",
			SLO:       "公告覆盖率≥95%、延迟≤1 小时",
			Coverage:  CoverageCovered,
			Gap:       "无",
			Batch:     "—",
		},

		// —— 外盘/汇率/亚太 ——
		{
			Key: "global_ohlcv", Name: "境外日线（美股与亚太指数）",
			Dimension: DimOffshore,
			Fields:    "symbol、trade_date、open、high、low、close、volume、adj_close",
			Frequency: "日频",
			Timing:    "对应市场收盘后",
			Storage:   "market.global_ohlcv",
			PIT:       "对应市场收盘后可见；时区与交易日历按源市场对齐",
			Owner:     "数据组",
			Cost:      "免费源（yahoo_finance、alpha_vantage）",
			SLO:       "覆盖率≥90% 池内标的、延迟≤1 交易日",
			Coverage:  CoverageCovered,
			Gap:       "无",
			Batch:     "—",
		},
		{
			Key: "fx_cnh", Name: "USD/CNH 汇率",
			Dimension: DimOffshore,
			Fields:    Unregistered, Frequency: Unregistered, Timing: Unregistered,
			Storage: Unregistered, PIT: Unregistered, Owner: "数据组（待指派）",
			Cost: Unregistered, SLO: Unregistered,
			Coverage: CoverageMissing,
			Gap:      "无汇率表与 connector 声明（V-32.P1 隔夜指标之一）",
			Batch:    "W6 · D-20（DATA-V2-W1-OVERNIGHT-SOURCE）",
		},
		{
			Key: "offshore_rates_risk", Name: "美债收益率与风险偏好（US10Y、A50、VIX）",
			Dimension: DimOffshore,
			Fields:    Unregistered, Frequency: Unregistered, Timing: Unregistered,
			Storage: Unregistered, PIT: Unregistered, Owner: "数据组（待指派）",
			Cost: Unregistered, SLO: Unregistered,
			Coverage: CoverageMissing,
			Gap:      "无 US10Y/A50/VIX 表与声明（V-32.P1 隔夜指标）",
			Batch:    "W6 · D-20（DATA-V2-W1-OVERNIGHT-SOURCE）",
		},

		// —— 衍生品/制度红利/内部镜像 ——
		{
			Key: "options_iv", Name: "期权 IV 曲面、PCR 与基差",
			Dimension: DimDerivative,
			Fields:    Unregistered, Frequency: Unregistered, Timing: Unregistered,
			Storage: Unregistered, PIT: Unregistered, Owner: "数据组（待指派）",
			Cost: Unregistered, SLO: Unregistered,
			Coverage: CoverageMissing,
			Gap:      "无期权合约模型与声明（V-16.P3 新资产类别，ADR 门禁未立）",
			Batch:    "W5 · D-16（DATA-V2-W1-NEW-ASSET-DECL）",
		},
		{
			Key: "convertible_bonds", Name: "可转债条款状态机",
			Dimension: DimDerivative,
			Fields:    Unregistered, Frequency: Unregistered, Timing: Unregistered,
			Storage: Unregistered, PIT: Unregistered, Owner: "数据组（待指派）",
			Cost: Unregistered, SLO: Unregistered,
			Coverage: CoverageMissing,
			Gap:      "无可转债下修/强赎状态机与声明（V-16.P3，ADR 门禁未立）",
			Batch:    "W5 · D-16（DATA-V2-W1-NEW-ASSET-DECL）",
		},
		{
			Key: "treasury_futures", Name: "国债期货期限结构",
			Dimension: DimDerivative,
			Fields:    Unregistered, Frequency: Unregistered, Timing: Unregistered,
			Storage: Unregistered, PIT: Unregistered, Owner: "数据组（待指派）",
			Cost: Unregistered, SLO: Unregistered,
			Coverage: CoverageMissing,
			Gap:      "无国债期货期限结构模型与声明（V-16.P3，ADR 门禁未立）",
			Batch:    "W5 · D-16（DATA-V2-W1-NEW-ASSET-DECL）",
		},

		// —— 审计与失效环境闭环 ——
		{
			Key: "governance_blacklist", Name: "治理名单（处罚与黑名单）",
			Dimension: DimAuditLoop,
			Fields:    Unregistered, Frequency: Unregistered, Timing: Unregistered,
			Storage: Unregistered, PIT: Unregistered, Owner: "数据组（待指派）",
			Cost: Unregistered, SLO: Unregistered,
			Coverage: CoverageMissing,
			Gap:      "无处罚/黑名单结构化源（V-31.P1 治理名单）",
			Batch:    "W6 · D-19（DATA-V2-W1-GOVERNANCE-SOURCE）",
		},
	}
}
