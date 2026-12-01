package ingest

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"tellurion-data/internal/catalog"
	"tellurion-data/internal/normalize"
)

// 写侧可见性闸门（`docs/db-schema.md` §6.1 的 D3 那一步）：归一化之后、
// 入库之前，按**该 data_type 自己声明**的可见锚点逐点校验。
//
// 三条纪律（§3 红线 + §6.3/§6.6）：
//  1. 判据是「**声明的那一列**非空且可解析」，不是「有一个长得像可见时间的
//     列非空」——`stock_fundamentals.available_date` 这类 COALESCE 生成列
//     永不为空，拿它当判据是假护栏（§6.3 专门点名）；
//  2. 缺锚点 ⇒ **整批拒收**（`ErrVisibleAtMissing`），不许用 mtime / 交易日
//     零点兜底；这与取数侧 `normalize.VisibleAsOf` 的批次语义同源；
//  3. 本包不读时钟、不推导「收盘时刻 / 披露日零点」一类语义值（那是 X1d
//     D2 回填与 §6.3 的重算规则，且 after_close 的 15:00 北京时刻对
//     `global_ohlcv` 这类境外源不成立）——锚点列的值就是可见时刻，
//     值不存在就拒，值存在就直接落 `VisibleAt`。
var (
	// ErrAnchorInvalid 是锚点列有值但解析不出时间。它与「缺锚点」
	// （ErrVisibleAtMissing）必须是两个错误：前者是数据形态坏了要修数据，
	// 后者是声明链断了要修采集。
	ErrAnchorInvalid = errors.New("ingest: visible anchor value is present but not a parsable date/datetime")
)

// anchorTimeLayouts 是锚点列字符串值的解析词表，从宽到严：带时区 RFC3339 →
// 不带时区的「日期 时刻」→ 纯日期。解析成功的时间值直接接受（connector 侧
// 已解析的形状不该被字符串化）。
var anchorTimeLayouts = []string{
	time.RFC3339Nano,
	"2006-01-02 15:04:05",
	"2006-01-02",
}

// DeclarationFor 返回某 data_type 在注册表里的声明。
//
// 没有任何 connector 声明该类型 ⇒ ErrDeclarationMissing（fail-closed：
// 写入路径不许给「没登记过可见语义」的类型放行）。
//
// 遍历顺序按 connector 名排序：多个源服务同一 data_type 时（如日线有
// tushare 与 mootdx），map 遍历顺序会让「取哪条声明」随机。排序让结果
// 可复现；若两条声明对同一类型的可见锚点不一致，那是注册面自相矛盾，
// 直接拒收而不是按名字顺序挑一个。
func (r *Registry) DeclarationFor(dataType string) (ConnectorDeclaration, error) {
	r.mu.RLock()
	names := make([]string, 0, len(r.connectors))
	for name := range r.connectors {
		names = append(names, name)
	}
	r.mu.RUnlock()
	sort.Strings(names)

	var found ConnectorDeclaration
	have := false
	for _, name := range names {
		c, err := r.Get(name)
		if err != nil {
			continue
		}
		for _, d := range c.Declarations() {
			if d.DataType != dataType {
				continue
			}
			if have && (d.VisibleField != found.VisibleField || d.TimeSemantics != found.TimeSemantics) {
				return ConnectorDeclaration{}, fmt.Errorf("%w: data type %q has conflicting declarations (visible anchor %q vs %q)",
					ErrDeclarationMismatch, dataType, found.VisibleField, d.VisibleField)
			}
			if !have {
				found, have = d, true
			}
		}
	}
	if !have {
		return ConnectorDeclaration{}, fmt.Errorf("%w: no registered connector declares data type %q", ErrDeclarationMissing, dataType)
	}
	return found, nil
}

// GatePoints 是写侧闸门：逐点校验声明的可见锚点，给每个点落 `VisibleAt`。
//
// 返回值是新切片（含填好 VisibleAt 的点拷贝），输入不被修改；**任一点
// 违规即整批拒收**，错误信息点名第一条违规记录，不给「少一条」的静默丢弃
// 留空间（§6.1：门一开，「少一条进统计」变成「少可见时点整批拒收」）。
func GatePoints(decl ConnectorDeclaration, points []UnifiedDataPoint) ([]UnifiedDataPoint, error) {
	if !decl.TimeSemantics.Valid() {
		return nil, fmt.Errorf("%w: gate needs a declared time semantics, got %q", ErrDeclarationInvalid, decl.TimeSemantics)
	}
	field := strings.TrimSpace(decl.VisibleField)
	if field == "" {
		return nil, fmt.Errorf("%w: gate needs a declared visible anchor field", ErrDeclarationMismatch)
	}

	out := make([]UnifiedDataPoint, 0, len(points))
	for i, p := range points {
		visible, err := anchorValue(decl, p, field)
		if err != nil {
			return nil, fmt.Errorf("point[%d] %s %s: %w", i, p.Symbol, p.TradeTime.Format(time.RFC3339), err)
		}
		gated := p
		// `VisibleAt` 在契约里是 `*time.Time`（v0.17.0，nil = 尚未填写）：
		// 闸门就是把它从「未填写」翻成「已填写」的那一步，所以这里必须落一个
		// 非 nil 指针（anchorValue 已拒绝零值锚点）。
		gated.VisibleAt = &visible
		out = append(out, gated)
	}
	return out, nil
}

// anchorValue 取单点的可见锚点值：保留锚点走 TradeTime，其余走 Data 列。
func anchorValue(decl ConnectorDeclaration, p UnifiedDataPoint, field string) (time.Time, error) {
	if field == VisibleFieldTradeTime {
		if p.TradeTime.IsZero() {
			return time.Time{}, fmt.Errorf("%w: anchor %q resolves to TradeTime which is zero", ErrVisibleAtMissing, field)
		}
		return p.TradeTime.UTC(), nil
	}
	raw, ok := p.Data[field]
	if !ok || raw == nil {
		return time.Time{}, fmt.Errorf("%w: anchor column %q is absent or NULL", ErrVisibleAtMissing, field)
	}
	switch v := raw.(type) {
	case time.Time:
		if v.IsZero() {
			return time.Time{}, fmt.Errorf("%w: anchor column %q is zero", ErrVisibleAtMissing, field)
		}
		return v.UTC(), nil
	case string:
		if strings.TrimSpace(v) == "" {
			return time.Time{}, fmt.Errorf("%w: anchor column %q is empty", ErrVisibleAtMissing, field)
		}
		for _, layout := range anchorTimeLayouts {
			if t, err := time.Parse(layout, v); err == nil {
				return t.UTC(), nil
			}
		}
		return time.Time{}, fmt.Errorf("%w: anchor column %q value %q matches none of %v",
			ErrAnchorInvalid, field, v, anchorTimeLayouts)
	default:
		return time.Time{}, fmt.Errorf("%w: anchor column %q has Go type %T (want string or time.Time)",
			ErrAnchorInvalid, field, raw)
	}
}

// ErrVisibleAtMissing 是取数侧 PIT 闸门的哨兵（normalize 包定义），写入侧
// 复用同一个：缺可见时间在两条路径上都是「整批拒收」，不该有两个名字。
var ErrVisibleAtMissing = normalize.ErrVisibleAtMissing

// —— 入库质量门（`I-V05.P6` + `I-V16.P5`，W1 派单 F-5 合并） ——
//
// 七项统一检查表只有一张，在 `internal/catalog/slo.go`（`catalog.QualityChecklist`）：
// 五项质量（缺失率 / 异常 / 时间戳单调 / 复权一致 / 跨源一致）+ 两项时效
// （覆盖率 / 延迟）。入库门与 SLO 判定读同一张表，避免出现两个「缺失率」阈值。
//
// 本节的职责边界：
//   - **算指标**不是本节的事：缺失率要按声明里的必填字段算、复权一致要读复权
//     账本、跨源一致要看裁决留痕（`normalize.Reconcile` 的冲突记录），这些都在
//     各自的腿里做，本节只接收**实测值**；
//   - **判阈值**才是本节的事：逐项比对、任何一项不合格即整批拒收，并把项名、
//     实测值、阈值、owner 一起写进错误 —— 「少一条进统计」与「静默降级」都不行。
//
// 与 `GatePoints` 的分工：`GatePoints` 是逐点的可见锚点闸门（签名与行为不动），
// 本节是批次级质量门；两者串联时先过锚点、再过质量。

// QualityMetrics 是一批数据在七项检查上的实测值（口径见检查表 Scope 列）。
type QualityMetrics struct {
	// MissingRate 是缺失率（必填字段为空的点 / 总点数）。
	MissingRate float64
	// OutlierRate 是异常率（越界或自相矛盾的点 / 总点数）。
	OutlierRate float64
	// TimestampBreaks 是同标的下时间倒退的次数。
	TimestampBreaks int
	// AdjustmentMismatches 是与复权基准账本对不上的条数。
	AdjustmentMismatches int
	// CrossSourceConflicts 是同键异值且没有裁决留痕的条数。
	CrossSourceConflicts int
	// Coverage 是覆盖率（实际到位 / 应有）。
	Coverage float64
	// Latency 是批次最晚可见时刻到入库时刻的间隔。
	Latency time.Duration
}

// observed 把实测值映射到检查项；不属于七项的项返回 false（检查表加项时这里必须同步）。
func (m QualityMetrics) observed(item catalog.QualityItem) (float64, bool) {
	switch item {
	case catalog.ItemMissingRate:
		return m.MissingRate, true
	case catalog.ItemOutlier:
		return m.OutlierRate, true
	case catalog.ItemTimestampMonotonic:
		return float64(m.TimestampBreaks), true
	case catalog.ItemAdjustmentConsistency:
		return float64(m.AdjustmentMismatches), true
	case catalog.ItemCrossSourceConsistency:
		return float64(m.CrossSourceConflicts), true
	case catalog.ItemCoverage:
		return m.Coverage, true
	case catalog.ItemLatency:
		return m.Latency.Seconds(), true
	}
	return 0, false
}

// QualityFailure 是一项不合格的留痕（项名 + 实测值 + 阈值 + owner）。
type QualityFailure struct {
	// Item 是不合格的检查项。
	Item catalog.QualityItem
	// Observed 是实测值（按 Unit 计量）。
	Observed float64
	// Limit 是阈值。
	Limit float64
	// Direction 是达标方向。
	Direction catalog.Direction
	// Unit 是计量单位。
	Unit string
	// Owner 是该项的责任人（来自统一检查表）。
	Owner string
}

// QualityGateError 是一次拒收的完整原因：批次 + 全部不合格项（不是只报第一条）。
//
// 全列出来而不是 fail-fast：一次补齐比「修一条、跑一次、再红」省得多，
// 且评审能一眼看出这批数据到底坏在哪几处。
type QualityGateError struct {
	// Batch 是批次标识（调用方给，如 `daily:tushare:2026-01-15`）。
	Batch string
	// Failures 是不合格的项（检查表顺序）。
	Failures []QualityFailure
}

// Error 渲染拒收原因：逐项「项名 实测 X 方向 阈值 Y（owner）」。
func (e *QualityGateError) Error() string {
	parts := make([]string, 0, len(e.Failures))
	for _, f := range e.Failures {
		parts = append(parts, fmt.Sprintf("%s 实测 %s %s 阈值 %s%s（%s）",
			f.Item, formatObserved(f.Observed), f.Direction, formatObserved(f.Limit), unitSuffix(f.Unit), f.Owner))
	}
	return fmt.Sprintf("%s: 批次 %q 有 %d 项不合格 —— %s",
		ErrQualityGate.Error(), e.Batch, len(e.Failures), strings.Join(parts, "；"))
}

// Unwrap 让 errors.Is(err, ErrQualityGate) 成立。
func (e *QualityGateError) Unwrap() error { return ErrQualityGate }

// ErrQualityGate 是批次质量门拒收的哨兵。
var ErrQualityGate = errors.New("ingest: quality gate rejected the batch")

// formatObserved 统一实测值/阈值的渲染：去掉多余的尾零，保证错误文本可断言。
func formatObserved(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

// unitSuffix 给数值补单位（比例类不补，避免「0.95比例」这种冗余）。
func unitSuffix(unit string) string {
	if unit == "" || unit == "比例" {
		return ""
	}
	return unit
}

// EvaluateQuality 按统一检查表判定一批数据：全通过返回 nil，任一项不合格返回
// `*QualityGateError`（errors.Is 可判 `ErrQualityGate`）。
//
// 检查表是唯一口径来源：本函数不持有任何阈值。表加项而 `QualityMetrics` 没跟上时
// 直接报错（开发期错误），不让「新项默认通过」混过去。
func EvaluateQuality(batch string, m QualityMetrics) error {
	var failures []QualityFailure
	for _, rule := range catalog.QualityChecklist() {
		observed, ok := m.observed(rule.Item)
		if !ok {
			return fmt.Errorf("ingest: quality gate has no measurement for checklist item %q（检查表与 QualityMetrics 漂移）", rule.Item)
		}
		if rule.Pass(observed) {
			continue
		}
		failures = append(failures, QualityFailure{
			Item:      rule.Item,
			Observed:  observed,
			Limit:     rule.Limit,
			Direction: rule.Direction,
			Unit:      rule.Unit,
			Owner:     rule.Owner,
		})
	}
	if len(failures) == 0 {
		return nil
	}
	return &QualityGateError{Batch: batch, Failures: failures}
}
