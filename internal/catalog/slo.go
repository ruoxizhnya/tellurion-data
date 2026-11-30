package catalog

// 数据质量与时效的 SLO（`I-V16.P5`）与**唯一一张**质量检查表（`I-V05.P6` 与
// `I-V16.P5` 的合并，见 W1 派单 F-5）。
//
// 存在的理由：两条设计分头要求「把入库质量门扩成五项」与「把 SLO 扩成四项」，
// 指标集合重叠（缺失率/异常两边都有）且都落在 `internal/ingest/gate.go` 同一文件。
// 若各写一套，就会出现两个 Gate 类型、两个「缺失率」阈值，谁先跑谁说了算。
//
// 本文件因此承担两个角色：
//  1. **七项统一检查表**（`QualityChecklist`）：五项质量（缺失率/异常/时间戳单调/
//     复权一致/跨源一致）+ 两项时效（覆盖率/延迟），每项带阈值、方向、单位与 owner。
//     入库质量门（`ingest.EvaluateQuality`）与 SLO 判定都读这一张表；
//  2. **四类 SLO**（`SLOItems` = 覆盖率/延迟/缺失/异常）：按资产给目标值，并按
//     「达标 / 未达 / 未接入」三态判定。**未接入的资产不得默认通过** —— 没有数据
//     就没有覆盖率可言，把它读成「达标」正是 SLO 造假。
//
// 数值口径：分层默认档（`sloTargetsByTier`）是可评审的保守假设，逐资产的真实
// 目标待实测证据（`reports/v2/E-V05-1/quality-gate.md` 与 E-V16-1 宽度矩阵）落地后
// 收敛。机制先落地的理由与成本账本一致（`cost.go` 文件头）：判定逻辑与数值无关。

import (
	"errors"
	"fmt"
	"sort"
	"strings"
)

// QualityItem 是统一检查表的一项。
type QualityItem string

const (
	// ItemMissingRate 是缺失率：必填字段为空的点占整批的比例（0~1）。
	ItemMissingRate QualityItem = "缺失率"
	// ItemOutlier 是异常率：越界/自相矛盾的值占整批的比例（0~1），如 high<low。
	ItemOutlier QualityItem = "异常"
	// ItemTimestampMonotonic 是时间戳单调：同标的下时间倒退的次数（计数）。
	ItemTimestampMonotonic QualityItem = "时间戳单调"
	// ItemAdjustmentConsistency 是复权一致：与复权基准账本对不上的条数（计数）。
	ItemAdjustmentConsistency QualityItem = "复权一致"
	// ItemCrossSourceConsistency 是跨源一致：同键异值且没有裁决留痕的条数（计数）。
	ItemCrossSourceConsistency QualityItem = "跨源一致"
	// ItemCoverage 是覆盖率：应有数据里实际到位的比例（0~1）。
	ItemCoverage QualityItem = "覆盖率"
	// ItemLatency 是延迟：批次最晚可见时刻到入库时刻的秒数（秒）。
	ItemLatency QualityItem = "延迟"
)

// Direction 是阈值的比较方向。
type Direction string

const (
	// AtMost 表示「不超过阈值即达标」（缺失率、延迟这类越小越好的指标）。
	AtMost Direction = "≤"
	// AtLeast 表示「不低于阈值即达标」（覆盖率这类越大越好的指标）。
	AtLeast Direction = "≥"
)

// Valid 判定方向是否合法。
func (d Direction) Valid() bool { return d == AtMost || d == AtLeast }

// QualityRule 是统一检查表的一行：项 + 阈值 + 方向 + 单位 + owner + 口径。
type QualityRule struct {
	// Item 是检查项。
	Item QualityItem
	// Limit 是阈值（按 Unit 计量）。
	Limit float64
	// Direction 是达标方向。
	Direction Direction
	// Unit 是计量单位（比例 / 次 / 秒）。
	Unit string
	// Owner 是该项不合格时的责任人（数据组内的腿）。
	Owner string
	// Scope 是这一项「怎么算」的口径说明，防止两侧各理解一套。
	Scope string
}

// Pass 判定实测值是否达标（含边界：等于阈值算达标）。
func (r QualityRule) Pass(observed float64) bool {
	if r.Direction == AtLeast {
		return observed >= r.Limit
	}
	return observed <= r.Limit
}

// qualityChecklist 是七项统一检查表（顺序固定：先 V-05 五项质量，再 V-16 两项时效）。
var qualityChecklist = []QualityRule{
	{
		Item: ItemMissingRate, Limit: 0.01, Direction: AtMost, Unit: "比例",
		Owner: "数据组（采集）",
		Scope: "整批里必填字段为空（含 NULL）的点 / 总点数；声明里 required 字段为准",
	},
	{
		Item: ItemOutlier, Limit: 0.005, Direction: AtMost, Unit: "比例",
		Owner: "数据组（质量门）",
		Scope: "越界或自相矛盾的点 / 总点数（high<low、量为负、涨跌幅超 ±20% 等形态校验）",
	},
	{
		Item: ItemTimestampMonotonic, Limit: 0, Direction: AtMost, Unit: "次",
		Owner: "数据组（归一化）",
		Scope: "同标的下 TradeTime 倒退的次数；跨标的比较不算",
	},
	{
		Item: ItemAdjustmentConsistency, Limit: 0, Direction: AtMost, Unit: "次",
		Owner: "数据组（复权账本）",
		Scope: "复权因子与 market.adjust_baseline_changes 账本对不上的条数",
	},
	{
		Item: ItemCrossSourceConsistency, Limit: 0, Direction: AtMost, Unit: "次",
		Owner: "数据组（双源裁决）",
		Scope: "同键异值且没有裁决留痕的条数（留痕格式见 normalize.Reconcile 的冲突记录）",
	},
	{
		Item: ItemCoverage, Limit: 0.95, Direction: AtLeast, Unit: "比例",
		Owner: "数据组（采集）",
		Scope: "实际到位标的×交易日 / 应有标的×交易日",
	},
	{
		Item: ItemLatency, Limit: 24 * 60 * 60, Direction: AtMost, Unit: "秒",
		Owner: "数据组（调度）",
		Scope: "批次最晚可见时刻（VisibleAt）到入库时刻（IngestTime）的秒数",
	},
}

// QualityChecklist 返回七项统一检查表（拷贝，顺序固定）。
func QualityChecklist() []QualityRule {
	out := make([]QualityRule, len(qualityChecklist))
	copy(out, qualityChecklist)
	return out
}

// QualityRuleFor 按项取检查表的一行。
func QualityRuleFor(item QualityItem) (QualityRule, bool) {
	for _, r := range qualityChecklist {
		if r.Item == item {
			return r, true
		}
	}
	return QualityRule{}, false
}

// SLOItems 是四类 SLO（覆盖率 / 延迟 / 缺失 / 异常），顺序固定。
//
// 四类全部来自统一检查表，不另立指标：SLO 是「按资产收紧或放宽的那一档」，
// 而不是另一套口径。
func SLOItems() []QualityItem {
	return []QualityItem{ItemCoverage, ItemLatency, ItemMissingRate, ItemOutlier}
}

// SLOTargets 是单资产四类 SLO 的目标值。
type SLOTargets struct {
	// Coverage 是覆盖率目标（≥）。
	Coverage float64
	// LatencySeconds 是延迟目标（≤，秒）。
	LatencySeconds float64
	// MissingRate 是缺失率目标（≤）。
	MissingRate float64
	// OutlierRate 是异常率目标（≤）。
	OutlierRate float64
}

// For 按 SLO 项取目标值；不属于四类 SLO 的项返回 false。
func (t SLOTargets) For(item QualityItem) (float64, bool) {
	switch item {
	case ItemCoverage:
		return t.Coverage, true
	case ItemLatency:
		return t.LatencySeconds, true
	case ItemMissingRate:
		return t.MissingRate, true
	case ItemOutlier:
		return t.OutlierRate, true
	}
	return 0, false
}

// sloTargetsByTier 是分层默认目标：层越高（P0 最高）要求越紧。
//
// 口径：P0 是生产必备（日线/分钟线/快照/主数据），要求覆盖率 99%、当日 18:00 前
// 到位；P1/P2 逐级放宽；P3（外盘/衍生品）与 P4（另类）只要求可研究。逐资产差异
// （如实时快照的秒级延迟）等实测证据落地后按资产覆盖，不在这里臆造 24 套数字。
var sloTargetsByTier = map[Tier]SLOTargets{
	TierP0: {Coverage: 0.99, LatencySeconds: 18 * 60 * 60, MissingRate: 0.001, OutlierRate: 0.0005},
	TierP1: {Coverage: 0.95, LatencySeconds: 48 * 60 * 60, MissingRate: 0.005, OutlierRate: 0.001},
	TierP2: {Coverage: 0.90, LatencySeconds: 48 * 60 * 60, MissingRate: 0.01, OutlierRate: 0.002},
	TierP3: {Coverage: 0.90, LatencySeconds: 24 * 60 * 60, MissingRate: 0.01, OutlierRate: 0.002},
	TierP4: {Coverage: 0.80, LatencySeconds: 72 * 60 * 60, MissingRate: 0.02, OutlierRate: 0.005},
}

// SLO 是单资产的服务目标判定上下文。
type SLO struct {
	// Key 是目录键。
	Key string
	// Tier 是分层（目标值按层取）。
	Tier Tier
	// Connected 标记该资产是否已接入。未接入资产的四类 SLO 一律「未接入」。
	Connected bool
	// Owner 是目录里登记的 owner。
	Owner string
	// Targets 是四类目标值。
	Targets SLOTargets
}

// SLO 状态三态。**没有「默认达标」这一态**。
type SLOStatus string

const (
	// SLOAchieved 表示实测值满足目标。
	SLOAchieved SLOStatus = "达标"
	// SLOMissed 表示有数据但没达到目标。
	SLOMissed SLOStatus = "未达"
	// SLONotConnected 表示该资产尚未接入，SLO 无从判定（不得读成达标）。
	SLONotConnected SLOStatus = "未接入"
)

// SLO 判定错误。
var (
	// ErrSLONotConnected 是未接入资产走策略准入 —— 没有数据不等于「质量没问题」。
	ErrSLONotConnected = errors.New("catalog: data asset is not connected, its SLO cannot be treated as met")
	// ErrSLOMissed 是实测值未达 SLO。
	ErrSLOMissed = errors.New("catalog: SLO not met")
)

// AssetSLO 取单资产的 SLO 定义（未登记资产返回 ErrUnregistered）。
//
// Connected 只看「是否整类未接入」：`部分接入` 仍有真实数据可判，按已接入处理，
// 缺口由目录的 Gap 列表达，不在这里重复判一次。
func AssetSLO(key string) (SLO, error) {
	e, ok := defaultRegistry.Lookup(strings.TrimSpace(key))
	if !ok {
		return SLO{}, fmt.Errorf("%w: %q", ErrUnregistered, key)
	}
	tier := e.Tier()
	targets, ok := sloTargetsByTier[tier]
	if !ok {
		return SLO{}, fmt.Errorf("%w（资产 %s 的分层 %s 没有默认 SLO）", ErrInvalidTier, e.Key, tier)
	}
	return SLO{
		Key:       e.Key,
		Tier:      tier,
		Connected: e.Coverage != CoverageMissing,
		Owner:     e.Owner,
		Targets:   targets,
	}, nil
}

// SLOObservation 是一批数据的 SLO 实测值。
type SLOObservation struct {
	// Coverage 是覆盖率（0~1）。
	Coverage float64
	// LatencySeconds 是延迟（秒）。
	LatencySeconds float64
	// MissingRate 是缺失率（0~1）。
	MissingRate float64
	// OutlierRate 是异常率（0~1）。
	OutlierRate float64
}

// For 按 SLO 项取实测值。
func (o SLOObservation) For(item QualityItem) (float64, bool) {
	switch item {
	case ItemCoverage:
		return o.Coverage, true
	case ItemLatency:
		return o.LatencySeconds, true
	case ItemMissingRate:
		return o.MissingRate, true
	case ItemOutlier:
		return o.OutlierRate, true
	}
	return 0, false
}

// SLOItemStatus 是四类 SLO 的单条判定结果。
type SLOItemStatus struct {
	// Item 是 SLO 项。
	Item QualityItem
	// Direction 是达标方向（来自统一检查表）。
	Direction Direction
	// Unit 是计量单位（来自统一检查表）。
	Unit string
	// Observed 是实测值。
	Observed float64
	// Target 是目标值。
	Target float64
	// Status 是三态判定。
	Status SLOStatus
}

// Evaluate 按四类 SLO 逐项判定（顺序固定）。
//
// 未接入资产不参与数值比较：直接四项 `未接入`。理由是没有数据时任何实测值都只是
// 「没测」，把它填成 100% 就是造假。
func (s SLO) Evaluate(o SLOObservation) []SLOItemStatus {
	items := SLOItems()
	out := make([]SLOItemStatus, 0, len(items))
	for _, item := range items {
		rule, ok := QualityRuleFor(item)
		target, hasTarget := s.Targets.For(item)
		status := SLOItemStatus{Item: item, Target: target, Observed: 0, Status: SLONotConnected}
		if ok {
			status.Direction = rule.Direction
			status.Unit = rule.Unit
		}
		if hasTarget && ok {
			observed, _ := o.For(item)
			status.Observed = observed
			if s.Connected {
				if rule.Pass(observed) {
					status.Status = SLOAchieved
				} else {
					status.Status = SLOMissed
				}
			}
		}
		out = append(out, status)
	}
	return out
}

// Check 是策略准入判定：未接入或任一项未达 ⇒ 报错（不达标进不了策略）。
func (s SLO) Check(o SLOObservation) error {
	if !s.Connected {
		return fmt.Errorf("%w: %s 的四类 SLO 均标未接入", ErrSLONotConnected, s.Key)
	}
	var missed []string
	for _, st := range s.Evaluate(o) {
		if st.Status != SLOMissed {
			continue
		}
		missed = append(missed, fmt.Sprintf("%s 实测 %.4g %s 目标 %.4g（%s）",
			st.Item, st.Observed, st.Direction, st.Target, st.Unit))
	}
	if len(missed) == 0 {
		return nil
	}
	sort.Strings(missed)
	return fmt.Errorf("%w: %s —— %s", ErrSLOMissed, s.Key, strings.Join(missed, "；"))
}

// AllSLOSummary 返回全目录 24 项的 SLO 定义与连接状态（按分层从 P0 到 P4 排序）。
//
// 供证据产物（quality-gate.md）逐行对表；不含实测值，测值来自运行期观测。
func AllSLOSummary() []SLO {
	keys := defaultRegistry.Keys()
	out := make([]SLO, 0, len(keys))
	for _, k := range keys {
		if s, err := AssetSLO(k); err == nil {
			out = append(out, s)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Tier != out[j].Tier {
			return tierRank(out[i].Tier) < tierRank(out[j].Tier)
		}
		return out[i].Key < out[j].Key
	})
	return out
}
