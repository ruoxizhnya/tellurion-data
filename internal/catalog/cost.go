package catalog

// 数据成本账本（V-05.P4，`I-V05.P4`）：采集、维护、延迟、存储四类成本按资产
// 逐项登记，**超预算必须显式批准**，不允许静默通过。
//
// 计价口径是**离线假设表**（`DefaultUnitPrice` + `DefaultCostInputs`），不是
// 账单：单价与用量都是可评审的常量，真实用量待 D-01（`internal/lake`）与
// E-V44-1 的实测证据落地后替换。之所以先落机制：账本的价值在「超预算拦得住」，
// 而拦截逻辑与用量数值无关——数值换掉，规则不动。
//
// 四类成本的语义边界：
//   - 采集：按每日行数折算的取数与清洗开销；
//   - 维护：人工核对/修数据的人时；
//   - 延迟：为满足时效档位额外付的费用（实时 > 盘后 > 日频）；
//   - 存储：按 GB/月折算的落库与备份开销。

import (
	"encoding/csv"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// CostKind 是四类成本之一。
type CostKind string

const (
	// CostIngest 是采集成本。
	CostIngest CostKind = "采集"
	// CostMaintain 是维护成本。
	CostMaintain CostKind = "维护"
	// CostLatency 是延迟成本。
	CostLatency CostKind = "延迟"
	// CostStorage 是存储成本。
	CostStorage CostKind = "存储"
)

// knownCostKinds 是四类成本固定顺序（CSV 列序与校验共用）。
var knownCostKinds = []CostKind{CostIngest, CostMaintain, CostLatency, CostStorage}

// KnownCostKinds 返回四类成本（拷贝）。
func KnownCostKinds() []CostKind { return append([]CostKind(nil), knownCostKinds...) }

// CostStatus 是账本行的预算判定结果。
type CostStatus string

const (
	// CostWithinBudget 表示在预算内。
	CostWithinBudget CostStatus = "在预算内"
	// CostRequiresApproval 表示超预算且未获批准 —— 必须显式批准才能继续。
	CostRequiresApproval CostStatus = "需批准"
	// CostApproved 表示超预算但已获显式批准。
	CostApproved CostStatus = "已批准"
	// CostNotConnected 表示该资产本身尚未接入，不计价（不等于「在预算内」）。
	CostNotConnected CostStatus = "未接入"
)

// 账本错误哨兵。
var (
	// ErrNegativeCost 是成本为负（记账错误，不是「折扣」）。
	ErrNegativeCost = errors.New("catalog: cost amount must not be negative")
	// ErrBudgetNotSet 是预算为 0/负（没有预算就没有「超预算」可言）。
	ErrBudgetNotSet = errors.New("catalog: monthly budget must be positive")
	// ErrApprovalRequired 是超预算且未批准 —— 调用方必须走显式批准，不得静默放行。
	ErrApprovalRequired = errors.New("catalog: cost over budget requires explicit approval")
)

// UnitPrice 是离线计价单价（元）。
type UnitPrice struct {
	// IngestPerThousandRows 是采集单价（元/千行）。
	IngestPerThousandRows float64
	// StoragePerGBMonth 是存储单价（元/GB/月）。
	StoragePerGBMonth float64
	// MaintainPerHour 是维护单价（元/人时）。
	MaintainPerHour float64
	// LatencyMonthly 是延迟档位月费（元/月），下标即档位 0~3。
	LatencyMonthly [4]float64
}

// DefaultUnitPrice 是离线假设表的单价（见文件头：非账单）。
func DefaultUnitPrice() UnitPrice {
	return UnitPrice{
		IngestPerThousandRows: 0.02,
		StoragePerGBMonth:     1.20,
		MaintainPerHour:       150,
		LatencyMonthly:        [4]float64{0, 50, 200, 500},
	}
}

// CostInput 是单资产的用量与预算（离线假设值）。
type CostInput struct {
	// Asset 是目录键。
	Asset string
	// RowsPerDay 是日均入库行数。
	RowsPerDay float64
	// StorageGB 是占用存储（GB）。
	StorageGB float64
	// MaintainHours 是月度维护人时。
	MaintainHours float64
	// LatencyTier 是延迟档位（0~3，对应 UnitPrice.LatencyMonthly 下标）。
	LatencyTier int
	// Budget 是月度预算（元）。
	Budget float64
	// Approved 是超预算是否已获显式批准。
	Approved bool
}

// CostEntry 是账本的一行（月度成本，元/月）。
type CostEntry struct {
	// Asset 是目录键。
	Asset string
	// Ingest 是采集成本。
	Ingest float64
	// Maintain 是维护成本。
	Maintain float64
	// Latency 是延迟成本。
	Latency float64
	// Storage 是存储成本。
	Storage float64
	// Budget 是月度预算。
	Budget float64
	// Approved 是超预算是否已获批。
	Approved bool
	// NotConnected 标记该资产尚未接入（不计价）。
	NotConnected bool
}

// Amount 按成本类别取值；第二返回值恒为 true（四类永远齐备），
// 保留 bool 是为了让「类别拼错」在调用侧显式失败而不是拿到 0。
func (c CostEntry) Amount(kind CostKind) (float64, bool) {
	switch kind {
	case CostIngest:
		return c.Ingest, true
	case CostMaintain:
		return c.Maintain, true
	case CostLatency:
		return c.Latency, true
	case CostStorage:
		return c.Storage, true
	}
	return 0, false
}

// Total 返回四类成本合计。
func (c CostEntry) Total() float64 { return c.Ingest + c.Maintain + c.Latency + c.Storage }

// OverBudget 判定合计是否超预算。
func (c CostEntry) OverBudget() bool { return c.Total() > c.Budget }

// Status 返回预算判定：未接入 > 在预算内 > 已批准 > 需批准。
//
// 「需批准」永不自动变成「在预算内」：只有 Approved 显式置位才会变成「已批准」。
func (c CostEntry) Status() CostStatus {
	switch {
	case c.NotConnected:
		return CostNotConnected
	case !c.OverBudget():
		return CostWithinBudget
	case c.Approved:
		return CostApproved
	default:
		return CostRequiresApproval
	}
}

// Check 对单行做准入判定：超预算未批准即 ErrApprovalRequired（带实测合计与预算）。
func (c CostEntry) Check() error {
	if c.Status() != CostRequiresApproval {
		return nil
	}
	return fmt.Errorf("%w: %s 月合计 %.2f 元 > 预算 %.2f 元", ErrApprovalRequired, c.Asset, c.Total(), c.Budget)
}

// Validate 校验单行数值：成本非负、预算为正、资产在目录里登记过。
func (c CostEntry) Validate() error {
	for _, kind := range knownCostKinds {
		v, _ := c.Amount(kind)
		if v < 0 {
			return fmt.Errorf("%w: %s 的%s成本 %.2f", ErrNegativeCost, c.Asset, kind, v)
		}
	}
	if c.Budget <= 0 {
		return fmt.Errorf("%w: %s 预算 %.2f", ErrBudgetNotSet, c.Asset, c.Budget)
	}
	if err := defaultRegistry.EnsureRegistered(c.Asset); err != nil {
		return err
	}
	return nil
}

// Ledger 是账本（按资产唯一）。
type Ledger struct {
	entries []CostEntry
}

// NewLedger 校验并登记账本行：任一行不合格或资产重复即整体失败。
func NewLedger(entries []CostEntry) (Ledger, error) {
	seen := make(map[string]bool, len(entries))
	out := make([]CostEntry, 0, len(entries))
	for _, e := range entries {
		if strings.TrimSpace(e.Asset) == "" {
			return Ledger{}, fmt.Errorf("%w: 账本行缺资产键", ErrIncompleteEntry)
		}
		if seen[e.Asset] {
			return Ledger{}, fmt.Errorf("%w: %s", ErrDuplicateAsset, e.Asset)
		}
		if err := e.Validate(); err != nil {
			return Ledger{}, err
		}
		seen[e.Asset] = true
		out = append(out, e)
	}
	return Ledger{entries: out}, nil
}

// Entries 返回账本行（拷贝）。
func (l Ledger) Entries() []CostEntry { return append([]CostEntry(nil), l.entries...) }

// Total 返回全仓月成本合计。
func (l Ledger) Total() float64 {
	var sum float64
	for _, e := range l.entries {
		sum += e.Total()
	}
	return sum
}

// Approvals 返回「需批准」的资产键（排序）。
func (l Ledger) Approvals() []string {
	var out []string
	for _, e := range l.entries {
		if e.Status() == CostRequiresApproval {
			out = append(out, e.Asset)
		}
	}
	return out
}

// Check 对整本账做准入判定：任一行需批准即失败（错误里带全部待批资产）。
func (l Ledger) Check() error {
	pending := l.Approvals()
	if len(pending) == 0 {
		return nil
	}
	return fmt.Errorf("%w: 待批准 %s", ErrApprovalRequired, strings.Join(pending, "、"))
}

// costCSVHeader 是账本列头（固定七列，D-11 验收口径）。
var costCSVHeader = []string{"资产", "采集", "维护", "延迟", "存储", "合计", "是否超预算"}

// CSV 渲染成本账本。金额保留两位小数，输出可逐字节 diff。
func (l Ledger) CSV() string {
	var b strings.Builder
	w := csv.NewWriter(&b)
	_ = w.Write(costCSVHeader)
	for _, e := range l.entries {
		_ = w.Write([]string{
			e.Asset,
			formatMoney(e.Ingest), formatMoney(e.Maintain), formatMoney(e.Latency), formatMoney(e.Storage),
			formatMoney(e.Total()),
			string(e.Status()),
		})
	}
	w.Flush()
	return b.String()
}

// formatMoney 统一两位小数（CSV 逐字节可比）。
func formatMoney(v float64) string { return strconv.FormatFloat(v, 'f', 2, 64) }

// BuildLedger 按单价与用量构造账本：用量为 0 的资产（未接入）不计价，
// 但仍保留一行并把状态标成「未接入」，避免被读成「在预算内」。
func BuildLedger(price UnitPrice, inputs []CostInput) (Ledger, error) {
	entries := make([]CostEntry, 0, len(inputs))
	for _, in := range inputs {
		asset, ok := defaultRegistry.Lookup(in.Asset)
		if !ok {
			return Ledger{}, fmt.Errorf("%w: %q", ErrUnregistered, in.Asset)
		}
		tier := in.LatencyTier
		if tier < 0 || tier >= len(price.LatencyMonthly) {
			return Ledger{}, fmt.Errorf("%w: %s 延迟档位 %d 越界（0~%d）",
				ErrIncompleteEntry, in.Asset, tier, len(price.LatencyMonthly)-1)
		}
		entries = append(entries, CostEntry{
			Asset:        in.Asset,
			Ingest:       in.RowsPerDay * 30 / 1000 * price.IngestPerThousandRows,
			Maintain:     in.MaintainHours * price.MaintainPerHour,
			Latency:      price.LatencyMonthly[tier],
			Storage:      in.StorageGB * price.StoragePerGBMonth,
			Budget:       in.Budget,
			Approved:     in.Approved,
			NotConnected: asset.Coverage == CoverageMissing,
		})
	}
	return NewLedger(entries)
}

// DefaultCostInputs 是 24 项的离线用量假设（见文件头：非实测账单）。
//
// 数值口径：RowsPerDay 是「日均入库行数」量级估计，StorageGB 是当前落库体积
// 量级，MaintainHours 是月度人工核对人时，LatencyTier 是时效档位（0 日频 /
// 1 盘后 / 2 实时 / 3 逐笔）。未接入的资产用量为 0，由 Coverage 决定其状态
// 是「未接入」而不是「在预算内」。
func DefaultCostInputs() []CostInput {
	return []CostInput{
		// —— 股票自身与微结构 ——
		{Asset: "ohlcv_daily", RowsPerDay: 6000, StorageGB: 3, MaintainHours: 2, LatencyTier: 1, Budget: 1200},
		{Asset: "ohlcv_minute", RowsPerDay: 1_200_000, StorageGB: 60, MaintainHours: 3, LatencyTier: 2, Budget: 1200},
		{Asset: "realtime_quote", RowsPerDay: 24_000_000, StorageGB: 20, MaintainHours: 4, LatencyTier: 3, Budget: 3000},
		{Asset: "reference_master", RowsPerDay: 5200, StorageGB: 1, MaintainHours: 2, LatencyTier: 1, Budget: 900},
		{Asset: "capital_flow", RowsPerDay: 6000, StorageGB: 2, MaintainHours: 1, LatencyTier: 1, Budget: 800},
		{Asset: "margin_trading", RowsPerDay: 0, StorageGB: 0, MaintainHours: 0, LatencyTier: 0, Budget: 500},
		{Asset: "unlock_pledge_change", RowsPerDay: 0, StorageGB: 0, MaintainHours: 0, LatencyTier: 0, Budget: 500},
		// —— 财务与基本面 ——
		{Asset: "fundamental", RowsPerDay: 200, StorageGB: 2, MaintainHours: 2, LatencyTier: 0, Budget: 800},
		{Asset: "daily_basic", RowsPerDay: 6000, StorageGB: 2, MaintainHours: 1, LatencyTier: 1, Budget: 700},
		{Asset: "dividends_splits", RowsPerDay: 50, StorageGB: 1, MaintainHours: 1, LatencyTier: 0, Budget: 400},
		{Asset: "index_constituents", RowsPerDay: 20, StorageGB: 1, MaintainHours: 1, LatencyTier: 0, Budget: 400},
		{Asset: "etf_shares", RowsPerDay: 0, StorageGB: 0, MaintainHours: 0, LatencyTier: 0, Budget: 400},
		// —— 国内宏观/产业链/情绪 ——
		{Asset: "macro_series", RowsPerDay: 30, StorageGB: 1, MaintainHours: 1, LatencyTier: 0, Budget: 400},
		{Asset: "macro_calendar", RowsPerDay: 0, StorageGB: 0, MaintainHours: 0, LatencyTier: 0, Budget: 300},
		{Asset: "sector_snapshot", RowsPerDay: 800, StorageGB: 2, MaintainHours: 1, LatencyTier: 1, Budget: 600},
		{Asset: "top_list_limit_up", RowsPerDay: 500, StorageGB: 1, MaintainHours: 1, LatencyTier: 1, Budget: 500},
		{Asset: "announcements_news_hot", RowsPerDay: 20_000, StorageGB: 8, MaintainHours: 3, LatencyTier: 2, Budget: 1500},
		// —— 外盘/汇率/亚太 ——
		{Asset: "global_ohlcv", RowsPerDay: 2000, StorageGB: 2, MaintainHours: 1, LatencyTier: 1, Budget: 600},
		{Asset: "fx_cnh", RowsPerDay: 0, StorageGB: 0, MaintainHours: 0, LatencyTier: 0, Budget: 400},
		{Asset: "offshore_rates_risk", RowsPerDay: 0, StorageGB: 0, MaintainHours: 0, LatencyTier: 0, Budget: 400},
		// —— 衍生品/制度红利/内部镜像 ——
		{Asset: "options_iv", RowsPerDay: 0, StorageGB: 0, MaintainHours: 0, LatencyTier: 0, Budget: 600},
		{Asset: "convertible_bonds", RowsPerDay: 0, StorageGB: 0, MaintainHours: 0, LatencyTier: 0, Budget: 500},
		{Asset: "treasury_futures", RowsPerDay: 0, StorageGB: 0, MaintainHours: 0, LatencyTier: 0, Budget: 500},
		// —— 审计与失效环境闭环 ——
		{Asset: "governance_blacklist", RowsPerDay: 0, StorageGB: 0, MaintainHours: 0, LatencyTier: 0, Budget: 400},
	}
}

// DefaultLedger 用离线假设表构造账本（24 行，含未接入项）。
func DefaultLedger() (Ledger, error) {
	return BuildLedger(DefaultUnitPrice(), DefaultCostInputs())
}
