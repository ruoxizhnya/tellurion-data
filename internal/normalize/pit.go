// Package normalize 是「规范化 Normalization」限界上下文
// （`docs/ARCHITECTURE.md` §2.1）：把 connector 交来的数据统一成规范层形状。
//
// 今天承载三件事，都是 aggregator 取数路径上的纯函数：
//   - `Aggregate`：1m → 15m / 1d 的频率聚合（聚合口径见 `tellurion:docs/SPEC.md`
//     「规范层 Schema」节，本文件是数据服务侧的代码真相）；
//   - `VisibleAsOf`：PIT 闸门——可见时间点晚于 `as_of` 的记录一律不返回，
//     缺 `visible_at` 的批次整批拒收（`ErrVisibleAtMissing`）。
//   - `ResolveKnowledgeTimes`：公告/生效/修订三时间的解析与校验（ADR-050 的
//     条款与治理事件口径），时区、日历、时间轴顺序任一非法即阻断。
//
// 三者都不做 I/O、不读时钟、不读随机：同输入必然同输出，才配得上
// `dataset_snapshot_hash` 的可复现语义。
package normalize

import (
	"errors"
	"fmt"
	"time"

	"github.com/ruoxizhnya/tellurion-contracts/domain/market"

	"tellurion-data/internal/schema"
)

// ErrVisibleAtMissing 是 PIT 闸门的拒收信号：数据点缺可见时间点。
//
// 语义（`tellurion-data:docs/api-schema.md` §2）：**拒收该批次**，
// 不许用 mtime / 交易日零点等「看起来合理」的值兜底——未声明的可见性
// 就是泄漏，不是「永远可见」。
var ErrVisibleAtMissing = errors.New("normalize: data point has no visible_at")

// ErrFrequencyMismatch 是「记录自带频率与请求频率不符」。频率是记录自带
// 字段（ADR-031 §4.1），声明与形态不符即拒，不静默改写。
var ErrFrequencyMismatch = errors.New("normalize: bar frequency contradicts the requested frequency")

// VisibleAsOf 是 PIT 闸门：返回 `VisibleAt <= asOf` 的记录子集。
//
// 判据**不在本包定义**：谓词是 `schema.KnowledgeTimeVisibleAsOf`（与 contracts
// `market.OHLCV.VisibleBy` 同式），本函数只做三件事：
//
//  1. `asOf` 为零值 ⇒ 报错（调用方必须先给出物化上界，本函数不猜「现在」）；
//  2. 任一条记录缺 knowledge_time ⇒ **整批拒收**（`ErrVisibleAtMissing`），
//     错误信息点名第一条违规记录；
//  3. 其余按同一谓词过滤 —— 恰好等于 `asOf` 的记录**可见**（PIT 语义：可见
//     时刻不晚于观察时刻），`event_time`（`bar.Date`）**不参与**判定。
//
// 返回值是新切片，输入不被修改；顺序保持输入顺序（排序是调用方的事）。
func VisibleAsOf(bars []market.OHLCV, asOf time.Time) ([]market.OHLCV, error) {
	if asOf.IsZero() {
		return nil, fmt.Errorf("normalize: visible-as-of requires a non-zero as_of")
	}
	out := make([]market.OHLCV, 0, len(bars))
	for _, b := range bars {
		// 双时点：event_time = Date（事实发生），knowledge_time = VisibleAt（可知）。
		dt := schema.DualTime{EventTime: b.Date, KnowledgeTime: b.VisibleAt}
		if !dt.Usable() {
			return nil, fmt.Errorf("%w: %s %s", ErrVisibleAtMissing, b.Symbol, b.Date.Format(time.RFC3339))
		}
		if dt.VisibleAsOf(asOf) {
			out = append(out, b)
		}
	}
	return out, nil
}

// ─── 公告 / 生效 / 修订三时间（I-V16.P4，ADR-050 的 PIT 锚点） ─────

// KnowledgeTimes 是一个数据点的三时间。
//
// `AnnouncedAt` 必填（公告日 = 可知时刻）；`EffectiveAt`（生效）与
// `RevisedAt`（修订）可空，零值表示「未登记」——**不许用 `AnnouncedAt`
// 顶替**（ADR-049 D4：缺失与降级必须显式）。
type KnowledgeTimes struct {
	AnnouncedAt time.Time
	EffectiveAt time.Time
	RevisedAt   time.Time
}

// PITField 是三时间的字段名：错误原因必须点名到字段，调用方才能定位到源字段。
type PITField string

const (
	FieldAnnouncedAt PITField = "announced_at"
	FieldEffectiveAt PITField = "effective_at"
	FieldRevisedAt   PITField = "revised_at"
)

// TradingCalendar 判定某日是否交易日（注入，不在本包读日历表）。
//
// 实现按传入时刻的 **UTC 日期**判定：本包已把三时间归一到 UTC，日历只看日期。
type TradingCalendar interface {
	IsTradingDay(day time.Time) bool
}

// 三时间解析的拒收信号。缺日历属于装配错误，缺公告日属于数据缺失，
// 其余（未来时刻、时间轴倒序、生效日非交易日）属于数据非法。
var (
	ErrPITCalendarMissing = errors.New("normalize: trading calendar is required for knowledge-time resolution")
	ErrPITTimeMissing     = errors.New("normalize: knowledge time missing")
	ErrPITTimeInvalid     = errors.New("normalize: knowledge time invalid")
)

// PITResolution 是三时间的解析结果。
type PITResolution struct {
	// VisibleAt 是可见时刻（三时间中最早的一个，已归一到 UTC）。
	VisibleAt time.Time
	// Basis 点名 VisibleAt 取自哪个字段。
	Basis PITField
	// EffectiveKnown 报告生效时间是否登记。
	EffectiveKnown bool
	// Degraded 报告是否走了显式降级（当前唯一降级项：缺 effective_at）。
	Degraded bool
	// Degradation 是降级原因（Degraded 为 true 时非空）。
	Degradation string
	// Normalized 是非 UTC 输入被归一化的留痕（"字段: 原值 -> UTC"），
	// 空表示所有输入本来就是 UTC。错误路径上该留痕体现在错误信息里。
	Normalized []string
}

// ResolveKnowledgeTimes 解析并校验三时间，返回可见时刻与降级留痕。
//
// 规则（`I-V16.P4` 判据）：
//  1. `as_of` 必须非零（本函数不猜「现在」）；`cal` 必须给出（缺日历 fail-closed）；
//  2. `announced_at` 必填；另两个可空；
//  3. 非 UTC 输入**规范化到 UTC 并留痕**（`Normalized`），比较一律按瞬时；
//  4. 任一时刻晚于 `as_of` ⇒ 阻断（未来数据是前视，不是「稍后可见」）；
//  5. `revised_at < announced_at` ⇒ 阻断；`effective_at < announced_at` 同样阻断
//     ——生效不能早于可知，否则「取最早」会把可见时刻推到公告之前，直接构成前视；
//  6. `effective_at` 必须是交易日（日历校验），否则视为时区/日历换算错误；
//  7. 可见时刻取三时间中**最早**的一个；缺 `effective_at` 时**显式降级**：
//     `Degraded=true` + 原因，绝不悄悄拿 `announced_at` 当生效日。
func ResolveKnowledgeTimes(times KnowledgeTimes, asOf time.Time, cal TradingCalendar) (PITResolution, error) {
	if asOf.IsZero() {
		return PITResolution{}, fmt.Errorf("normalize: knowledge-time resolution requires a non-zero as_of")
	}
	if cal == nil {
		return PITResolution{}, ErrPITCalendarMissing
	}
	if times.AnnouncedAt.IsZero() {
		return PITResolution{}, fmt.Errorf("%w: %s", ErrPITTimeMissing, FieldAnnouncedAt)
	}

	out := PITResolution{EffectiveKnown: !times.EffectiveAt.IsZero()}
	normalize := func(field PITField, t time.Time) time.Time {
		if t.Location() == time.UTC {
			return t
		}
		utc := t.UTC()
		out.Normalized = append(out.Normalized,
			fmt.Sprintf("%s: %s -> %s", field, t.Format(time.RFC3339), utc.Format(time.RFC3339)))
		return utc
	}

	announced := normalize(FieldAnnouncedAt, times.AnnouncedAt)
	var effective time.Time
	if out.EffectiveKnown {
		effective = normalize(FieldEffectiveAt, times.EffectiveAt)
	}
	revisedKnown := !times.RevisedAt.IsZero()
	var revised time.Time
	if revisedKnown {
		revised = normalize(FieldRevisedAt, times.RevisedAt)
	}

	for _, t := range []struct {
		field PITField
		at    time.Time
	}{
		{FieldAnnouncedAt, announced},
		{FieldEffectiveAt, effective},
		{FieldRevisedAt, revised},
	} {
		if t.at.IsZero() {
			continue
		}
		if t.at.After(asOf) {
			return PITResolution{}, fmt.Errorf("%w: %s %s is after as_of %s",
				ErrPITTimeInvalid, t.field,
				t.at.Format(time.RFC3339), asOf.UTC().Format(time.RFC3339))
		}
	}

	if revisedKnown && revised.Before(announced) {
		return PITResolution{}, fmt.Errorf("%w: %s %s precedes %s %s",
			ErrPITTimeInvalid, FieldRevisedAt, revised.Format(time.RFC3339),
			FieldAnnouncedAt, announced.Format(time.RFC3339))
	}
	if out.EffectiveKnown && effective.Before(announced) {
		return PITResolution{}, fmt.Errorf("%w: %s %s precedes %s %s (visibility must not move ahead of announcement)",
			ErrPITTimeInvalid, FieldEffectiveAt, effective.Format(time.RFC3339),
			FieldAnnouncedAt, announced.Format(time.RFC3339))
	}
	if out.EffectiveKnown && !cal.IsTradingDay(effective) {
		return PITResolution{}, fmt.Errorf("%w: %s %s is not a trading day",
			ErrPITTimeInvalid, FieldEffectiveAt, effective.Format("2006-01-02"))
	}

	out.VisibleAt, out.Basis = announced, FieldAnnouncedAt
	if revisedKnown && revised.Before(out.VisibleAt) {
		out.VisibleAt, out.Basis = revised, FieldRevisedAt
	}
	if out.EffectiveKnown && effective.Before(out.VisibleAt) {
		out.VisibleAt, out.Basis = effective, FieldEffectiveAt
	}

	if !out.EffectiveKnown {
		out.Degraded = true
		out.Degradation = "effective_at 未登记：可见时刻只取已登记时间的较早者，不以 announced_at 顶替生效日（ADR-049 D4）"
	}
	return out, nil
}

// ValidateFrequency 校验每条记录自带的频率等于 want。
//
// 非聚合路径（请求 1m / 1d、源表本就是该频率）必须过这道校验：频率字段
// 是记录自己声明的，源侧填错时这里 fail-loud，而不是把 1m 当 15m 发出去。
func ValidateFrequency(bars []market.OHLCV, want market.Frequency) error {
	if !want.Valid() {
		return fmt.Errorf("%w: target %q is not a known frequency", ErrFrequencyMismatch, want.String())
	}
	for i, b := range bars {
		if b.Frequency != want {
			return fmt.Errorf("%w: bar[%d] %s %s declares %q, want %q",
				ErrFrequencyMismatch, i, b.Symbol, b.Date.Format(time.RFC3339), b.Frequency.String(), want.String())
		}
	}
	return nil
}
