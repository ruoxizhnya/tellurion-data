package normalize

// 双源裁决（`I-V05.P5`）：关键数据有冗余源时，「同一个键、两个源给了不同的值」
// 必须按**写下来的规则**裁决，并留痕；不允许「谁后到算谁」或「按 map 遍历顺序挑一个」。
//
// 三条纪律：
//  1. **规则先于数据**：裁决规则是显式入参（源优先级 / 新鲜度 / 字段级规则），
//     不在数据里推断「哪个源更可信」。规则没覆盖到的冲突 ⇒ 报错，不猜；
//  2. **去重坐标只有一份**：同源同键的重复沿用 `dataprotocol.UnifiedDataPoint.DeduplicateKey()`
//     与「保留首次出现」的语义（与 `ingest.Deduplicate` 同源同式）。本包不能反向
//     import `internal/ingest`（那是循环依赖：ingest 已 import 本包），所以复用的是
//     坐标函数与语义，而不是再写一遍公式；
//  3. **冲突留痕**：每个被裁决掉的来源都产出一条 `Conflict`（两个来源值 + 裁决结果 +
//     规则 id）。同键同值**不**产生冲突记录 —— 冗余源口径一致是正常态，不是冲突。
//
// 与成本账本的口径一致（`internal/catalog/cost.go`）：机制先落地，阈值/优先级这类
// 可评审数值由调用方给（今天 `internal/catalog` 的九列里没有「源优先级」列，本包
// 不发明它）。

import (
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"time"

	"github.com/ruoxizhnya/tellurion-contracts/dataprotocol"
)

// 规则 id：冲突记录里必须能回答「这条是按哪条规则裁的」。
const (
	// RuleIDSingleSource 表示该键只有一个来源，无需裁决。
	RuleIDSingleSource = "single_source"
	// RuleIDSourcePriority 表示按源优先级裁决（值小者优先）。
	RuleIDSourcePriority = "source_priority"
	// RuleIDFreshness 表示按新鲜度裁决（IngestTime 晚者胜）。
	RuleIDFreshness = "freshness"
	// ruleIDFieldPrefix 是字段级规则 id 的前缀（后接字段名）。
	ruleIDFieldPrefix = "field:"
)

// VisibleAtField 是冲突留痕里「可见时刻」的伪字段名。
//
// 两个源对同一事实给出不同可见时刻，与给出不同数值同样必须留痕：它直接决定
// 这条数据在 PIT 回放里什么时候「可以看见」。
const VisibleAtField = "visible_at"

// 裁决错误。
var (
	// ErrRuleInvalid 是规则表本身不合格（空来源名、负优先级、字段规则重复）。
	ErrRuleInvalid = errors.New("normalize: reconcile rule table is invalid")
	// ErrConflictUndecidable 是同键异值但没有规则能裁决 —— 报错，不猜。
	ErrConflictUndecidable = errors.New("normalize: cross-source conflict is not decidable by the configured rules")
)

// FieldRule 是「某字段固定取某来源」的字段级规则。
//
// 字段级规则的用途是覆盖点级裁决：如「成交额取 tushare（口径含大宗）而
// 收盘价取 mootdx（对齐 Tick 源）」。规则是强约束：指定的来源没给这个字段，
// 即视为无法裁决并报错，而不是悄悄回落到点级胜者。
type FieldRule struct {
	// Field 是 `Data` 里的键名。
	Field string
	// Source 是该字段的唯一来源（connector 名）。
	Source string
}

// ruleID 返回该字段规则的 id。
func (r FieldRule) ruleID() string { return ruleIDFieldPrefix + r.Field }

// ReconcileRules 是裁决规则表：源优先级 + 字段级规则。
//
// 两者都不给是合法的 —— 那表示「同键异值一律不动手」，此时出现冲突即
// ErrConflictUndecidable，调用方必须补齐规则才能继续。
type ReconcileRules struct {
	// Priorities 是源优先级：数值越小越可信（0 为最高）。未登记的源不参与优先级比较。
	Priorities map[string]int
	// Field 是字段级规则（同一字段只能有一条）。
	Field []FieldRule
}

// NewReconcileRules 校验并构造规则表（空规则表也合法）。
func NewReconcileRules(priorities map[string]int, fieldRules []FieldRule) (ReconcileRules, error) {
	rules := ReconcileRules{Priorities: make(map[string]int, len(priorities))}
	for src, pri := range priorities {
		rules.Priorities[src] = pri
	}
	rules.Field = append([]FieldRule(nil), fieldRules...)
	if err := rules.validate(); err != nil {
		return ReconcileRules{}, err
	}
	return rules, nil
}

// validate 校验规则表。两条硬约束：
//   - 来源名与字段名不得为空（空串会把「没配」当成「配了」）；
//   - 优先级不得为负（负值是记账错误，不是「更高优先级」）。
func (r ReconcileRules) validate() error {
	for src, pri := range r.Priorities {
		if strings.TrimSpace(src) == "" {
			return fmt.Errorf("%w: 优先级表里有空来源名", ErrRuleInvalid)
		}
		if pri < 0 {
			return fmt.Errorf("%w: 来源 %q 的优先级 %d 为负", ErrRuleInvalid, src, pri)
		}
	}
	seen := make(map[string]bool, len(r.Field))
	for _, rule := range r.Field {
		if strings.TrimSpace(rule.Field) == "" {
			return fmt.Errorf("%w: 字段级规则缺字段名", ErrRuleInvalid)
		}
		if strings.TrimSpace(rule.Source) == "" {
			return fmt.Errorf("%w: 字段 %q 的字段级规则缺来源名", ErrRuleInvalid, rule.Field)
		}
		if seen[rule.Field] {
			return fmt.Errorf("%w: 字段 %q 有两条字段级规则（后者不覆盖前者）", ErrRuleInvalid, rule.Field)
		}
		seen[rule.Field] = true
	}
	return nil
}

// fieldRule 返回某字段的字段级规则。
func (r ReconcileRules) fieldRule(field string) (FieldRule, bool) {
	for _, rule := range r.Field {
		if rule.Field == field {
			return rule, true
		}
	}
	return FieldRule{}, false
}

// FieldDifference 是一条冲突里的单个字段差异：两个来源值 + 裁决结果 + 规则 id。
type FieldDifference struct {
	// Field 是差异字段名（`Data` 键名，或 VisibleAtField）。
	Field string
	// Chosen 是点级胜者给的原始值（nil 表示它没有这个字段）。
	Chosen interface{}
	// Discarded 是被裁决掉的一侧给的原始值（nil 表示它没有这个字段）。
	Discarded interface{}
	// Result 是裁决后真正保留的值。
	//
	// 它与 Chosen 可能不同：字段级规则允许把某个字段改从别的来源取。
	Result interface{}
	// RuleID 是决定这个字段取值的规则 id。
	RuleID string
}

// Conflict 是一次「同键异值」的完整留痕：两个来源 + 裁决结果 + 规则 id。
type Conflict struct {
	// Key 是去重坐标（`DeduplicateKey()` 的输出）。
	Key string
	// ChosenSource 是被采纳的来源。
	ChosenSource string
	// DiscardedSource 是被裁决掉的来源。
	DiscardedSource string
	// RuleID 是点级裁决规则 id（字段级规则的 id 记在各 FieldDifference 上）。
	RuleID string
	// Differences 是逐字段差异（至少一条；同键同值不产生 Conflict）。
	Differences []FieldDifference
}

// ReconcileResult 是一次裁决的产出。
type ReconcileResult struct {
	// Points 是裁决后的唯一值（按首次出现顺序；输入不被修改）。
	Points []dataprotocol.UnifiedDataPoint
	// Conflicts 是逐条冲突留痕（与 Points 同序）。
	Conflicts []Conflict
	// Duplicates 是被丢弃的「同源同键」重复条数。
	Duplicates int
}

// Reconcile 按规则裁决同一个键的多源数据，返回唯一值 + 冲突留痕。
//
// 三条语义：
//   - 同源同键重复：保留首次出现、计数进 `Duplicates`（与 `ingest.Deduplicate`
//     同式）；跨源同键**不**去重，进入裁决；
//   - 点级裁决顺序：源优先级（唯一最小者胜）→ 新鲜度（`IngestTime` 晚者胜）→
//     报错（`ErrConflictUndecidable`，不猜）；
//   - 字段级规则优先于点级胜者：指定来源必须在本批里给出该字段的非 nil 值，
//     否则报错（规则无法执行不等于「按默认来」）。
func Reconcile(points []dataprotocol.UnifiedDataPoint, rules ReconcileRules) (ReconcileResult, error) {
	if err := rules.validate(); err != nil {
		return ReconcileResult{}, err
	}

	groups, order := groupByKey(points)
	result := ReconcileResult{Points: make([]dataprotocol.UnifiedDataPoint, 0, len(order))}
	for _, key := range order {
		group := groups[key]
		chosen, ruleID, err := rules.pick(group)
		if err != nil {
			return ReconcileResult{}, fmt.Errorf("normalize: 键 %s: %w", key, err)
		}
		merged, conflicts, err := rules.merge(key, chosen, ruleID, group)
		if err != nil {
			return ReconcileResult{}, err
		}
		result.Points = append(result.Points, merged)
		result.Conflicts = append(result.Conflicts, conflicts...)
	}
	result.Duplicates = countDuplicates(len(points), groups)
	return result, nil
}

// groupByKey 按去重坐标分组，并保留键的首次出现顺序。
func groupByKey(points []dataprotocol.UnifiedDataPoint) (map[string][]dataprotocol.UnifiedDataPoint, []string) {
	groups := make(map[string][]dataprotocol.UnifiedDataPoint, len(points))
	order := make([]string, 0, len(points))
	for _, p := range points {
		key := p.DeduplicateKey()
		if _, ok := groups[key]; !ok {
			order = append(order, key)
		}
		groups[key] = append(groups[key], p)
	}
	return groups, order
}

// countDuplicates 返回被丢弃的同源同键重复条数（输入条数 − 去重后条数）。
func countDuplicates(total int, groups map[string][]dataprotocol.UnifiedDataPoint) int {
	kept := 0
	for _, group := range groups {
		kept += len(dedupeSameSource(group))
	}
	return total - kept
}

// dedupeSameSource 在组内按来源去重，保留每个来源的首次出现。
//
// 跨源的同键点必须都留下来进入裁决：若按 `ingest.Deduplicate` 的「同键只留首次」
// 直接过滤，第二个源永远进不了裁决，「双源冲突」这件事就被静默抹平了。
func dedupeSameSource(group []dataprotocol.UnifiedDataPoint) []dataprotocol.UnifiedDataPoint {
	seen := make(map[string]bool, len(group))
	out := make([]dataprotocol.UnifiedDataPoint, 0, len(group))
	for _, p := range group {
		if seen[p.Source] {
			continue
		}
		seen[p.Source] = true
		out = append(out, p)
	}
	return out
}

// pick 选点级胜者：优先级 → 新鲜度 → 报错。
func (r ReconcileRules) pick(group []dataprotocol.UnifiedDataPoint) (dataprotocol.UnifiedDataPoint, string, error) {
	candidates := dedupeSameSource(group)
	if len(candidates) == 1 {
		return candidates[0], RuleIDSingleSource, nil
	}
	if winner, ok := r.pickByPriority(candidates); ok {
		return winner, RuleIDSourcePriority, nil
	}
	if winner, ok := pickByFreshness(candidates); ok {
		return winner, RuleIDFreshness, nil
	}
	return dataprotocol.UnifiedDataPoint{}, "", fmt.Errorf("%w: %d 个来源 %s 既无唯一优先级、也无唯一新鲜度",
		ErrConflictUndecidable, len(candidates), sourcesOf(candidates))
}

// pickByPriority 在「所有来源都登记了优先级、且最小者唯一」时返回胜者。
//
// 只登记了一半不算裁决依据：拿「已登记的赢未登记的」会把配置缺口当成结论。
func (r ReconcileRules) pickByPriority(candidates []dataprotocol.UnifiedDataPoint) (dataprotocol.UnifiedDataPoint, bool) {
	best, bestPri, ties := -1, 0, 0
	for i, c := range candidates {
		pri, ok := r.Priorities[c.Source]
		if !ok {
			return dataprotocol.UnifiedDataPoint{}, false
		}
		switch {
		case best < 0 || pri < bestPri:
			best, bestPri, ties = i, pri, 1
		case pri == bestPri:
			ties++
		}
	}
	if best < 0 || ties != 1 {
		return dataprotocol.UnifiedDataPoint{}, false
	}
	return candidates[best], true
}

// pickByFreshness 在「IngestTime 齐备且最晚者唯一」时返回胜者。
//
// IngestTime 零值不参与比较：零值意味着「调用方没注入落库时刻」，
// 拿它当「最旧」会让一条未注入的批悄悄输掉。
func pickByFreshness(candidates []dataprotocol.UnifiedDataPoint) (dataprotocol.UnifiedDataPoint, bool) {
	best, ties := -1, 0
	var bestAt time.Time
	for i, c := range candidates {
		at := c.IngestTime
		if at.IsZero() {
			return dataprotocol.UnifiedDataPoint{}, false
		}
		switch {
		case best < 0 || at.After(bestAt):
			best, bestAt, ties = i, at, 1
		case at.Equal(bestAt):
			ties++
		}
	}
	if best < 0 || ties != 1 {
		return dataprotocol.UnifiedDataPoint{}, false
	}
	return candidates[best], true
}

// merge 应用字段级规则并把裁决掉的来源记成冲突。
func (r ReconcileRules) merge(key string, chosen dataprotocol.UnifiedDataPoint, ruleID string, group []dataprotocol.UnifiedDataPoint) (dataprotocol.UnifiedDataPoint, []Conflict, error) {
	merged := chosen
	merged.Data = cloneData(chosen.Data)
	for _, rule := range r.Field {
		src, ok := findBySource(group, rule.Source)
		if !ok {
			return dataprotocol.UnifiedDataPoint{}, nil, fmt.Errorf("normalize: 键 %s 字段 %q: %w: 规则指定的来源 %q 不在本批",
				key, rule.Field, ErrConflictUndecidable, rule.Source)
		}
		v, ok := src.Data[rule.Field]
		if !ok || v == nil {
			return dataprotocol.UnifiedDataPoint{}, nil, fmt.Errorf("normalize: 键 %s 字段 %q: %w: 规则指定的来源 %q 没给这个字段",
				key, rule.Field, ErrConflictUndecidable, rule.Source)
		}
		merged.Data[rule.Field] = v
	}

	var conflicts []Conflict
	for _, other := range dedupeSameSource(group) {
		if other.Source == chosen.Source {
			continue
		}
		diffs := r.differences(merged, chosen, ruleID, other)
		if len(diffs) == 0 {
			continue
		}
		conflicts = append(conflicts, Conflict{
			Key:             key,
			ChosenSource:    chosen.Source,
			DiscardedSource: other.Source,
			RuleID:          ruleID,
			Differences:     diffs,
		})
	}
	return merged, conflicts, nil
}

// differences 列出两个**原始来源**在哪些字段上给了不同的值，并带上裁决结果。
//
// 差异判据是「两个来源的原始值不等」，不是「裁决结果与被裁掉的一侧不等」：
// 字段级规则可能把某字段改从败者取，此时两个来源仍然「给了不同的值」，
// 这件事必须留痕（否则「双源打架但被你用规则抹平」会从日志里消失）。
func (r ReconcileRules) differences(merged, chosen dataprotocol.UnifiedDataPoint, baseRuleID string, other dataprotocol.UnifiedDataPoint) []FieldDifference {
	var diffs []FieldDifference
	for _, f := range unionKeys(chosen.Data, other.Data) {
		if sameValue(chosen.Data[f], other.Data[f]) {
			continue
		}
		diffs = append(diffs, FieldDifference{
			Field:     f,
			Chosen:    chosen.Data[f],
			Discarded: other.Data[f],
			Result:    merged.Data[f],
			RuleID:    r.ruleIDFor(f, baseRuleID),
		})
	}
	if !sameVisibleAt(chosen.VisibleAt, other.VisibleAt) {
		diffs = append(diffs, FieldDifference{
			Field:     VisibleAtField,
			Chosen:    chosen.VisibleAt,
			Discarded: other.VisibleAt,
			Result:    merged.VisibleAt,
			RuleID:    r.ruleIDFor(VisibleAtField, baseRuleID),
		})
	}
	return diffs
}

// sameVisibleAt 判定两个可缺失的可见时刻是否同值（contracts v0.17.0 起是
// `*time.Time`，nil = 闸门尚未填写）。
//
// 口径：都未填 = 同值（不是「两个零时刻相等」）；一边未填一边有值 = 不同值。
// 把 nil 折成零时刻再比较，会让「未填写」与「可见于公元 1 年」混成同一个事实。
func sameVisibleAt(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Equal(*b)
}

// ruleIDFor 返回决定某字段取值的规则 id（字段级规则优先，否则用点级规则）。
func (r ReconcileRules) ruleIDFor(field, baseRuleID string) string {
	if rule, ok := r.fieldRule(field); ok {
		return rule.ruleID()
	}
	return baseRuleID
}

// findBySource 在组内按来源找点。
func findBySource(group []dataprotocol.UnifiedDataPoint, source string) (dataprotocol.UnifiedDataPoint, bool) {
	for _, p := range group {
		if p.Source == source {
			return p, true
		}
	}
	return dataprotocol.UnifiedDataPoint{}, false
}

// sameValue 判定两个字段值是否「同值」。
//
// 用 Go 值相等而不是模糊比较：单位或类型不同（`10` 与 `"10"`）是数据形态问题，
// 抹平它等于让「单位不一致」这类真冲突静默通过。
func sameValue(a, b interface{}) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return reflect.DeepEqual(a, b)
}

// cloneData 复制 Data 映射：裁决写的是拷贝，输入不被修改。
func cloneData(data map[string]interface{}) map[string]interface{} {
	if data == nil {
		return nil
	}
	out := make(map[string]interface{}, len(data))
	for k, v := range data {
		out[k] = v
	}
	return out
}

// unionKeys 返回两个映射键的并集（排序，保证冲突里的字段顺序稳定可 diff）。
func unionKeys(a, b map[string]interface{}) []string {
	seen := make(map[string]bool, len(a)+len(b))
	for k := range a {
		seen[k] = true
	}
	for k := range b {
		seen[k] = true
	}
	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// sourcesOf 是错误信息里的来源清单（排序，便于对账）。
func sourcesOf(candidates []dataprotocol.UnifiedDataPoint) []string {
	out := make([]string, 0, len(candidates))
	for _, c := range candidates {
		out = append(out, c.Source)
	}
	sort.Strings(out)
	return out
}
