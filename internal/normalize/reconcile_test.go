package normalize

import (
	"testing"
	"time"

	"github.com/ruoxizhnya/tellurion-contracts/dataprotocol"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// reconcilePoint 造一个日频点：键 = symbol|data_type|trade_time（同一 trade_time，
// 才能让两个来源落进同一个去重坐标）。
func reconcilePoint(source string, ingest time.Time, data map[string]interface{}) dataprotocol.UnifiedDataPoint {
	return dataprotocol.UnifiedDataPoint{
		Symbol:     "600519.SH",
		TradeTime:  time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC),
		Source:     source,
		DataType:   dataprotocol.DataTypeOHLCDaily,
		Data:       data,
		IngestTime: ingest,
		VisibleAt:  visibleAtPtr(time.Date(2026, 1, 15, 7, 0, 0, 0, time.UTC)),
	}
}

// visibleAtPtr 造一个已填写的可见时刻（契约 v0.17.0 起 `VisibleAt` 是 `*time.Time`，
// nil = 闸门未填写，不能拿零时刻冒充）。
func visibleAtPtr(t time.Time) *time.Time { return &t }

// TestDualSource 是 D-12（`I-V05.P5`）的门禁：同键异值必须按规则选出唯一值并留痕，
// 规则无法裁决必须报错（不猜），同键同值不得产生冲突记录。
func TestDualSource(t *testing.T) {
	older := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	newer := older.Add(time.Hour)

	t.Run("源优先级裁决并留痕", func(t *testing.T) {
		rules, err := NewReconcileRules(map[string]int{"tushare": 0, "mootdx": 1}, nil)
		require.NoError(t, err)
		points := []dataprotocol.UnifiedDataPoint{
			reconcilePoint("mootdx", newer, map[string]interface{}{"close": 10.5, "volume": 100}),
			reconcilePoint("tushare", older, map[string]interface{}{"close": 10.4, "volume": 100}),
		}

		got, err := Reconcile(points, rules)
		require.NoError(t, err)
		require.Len(t, got.Points, 1, "同键必须只剩唯一值")
		assert.Equal(t, "tushare", got.Points[0].Source, "优先级高的来源胜出")
		assert.EqualValues(t, 10.4, got.Points[0].Data["close"], "裁决结果必须是胜者的值")

		require.Len(t, got.Conflicts, 1, "同键异值必须生成冲突记录")
		conflict := got.Conflicts[0]
		assert.Equal(t, RuleIDSourcePriority, conflict.RuleID)
		assert.Equal(t, "tushare", conflict.ChosenSource)
		assert.Equal(t, "mootdx", conflict.DiscardedSource)
		require.Len(t, conflict.Differences, 1, "只有 close 不同，volume 相同不算差异")
		diff := conflict.Differences[0]
		assert.Equal(t, "close", diff.Field)
		assert.EqualValues(t, 10.4, diff.Chosen, "冲突记录必须带裁决结果")
		assert.EqualValues(t, 10.5, diff.Discarded, "冲突记录必须带被裁掉的一侧的值")
		assert.Equal(t, RuleIDSourcePriority, diff.RuleID)
	})

	t.Run("优先级相同则按新鲜度裁决", func(t *testing.T) {
		rules, err := NewReconcileRules(map[string]int{"tushare": 0, "mootdx": 0}, nil)
		require.NoError(t, err)
		points := []dataprotocol.UnifiedDataPoint{
			reconcilePoint("tushare", older, map[string]interface{}{"close": 10.4}),
			reconcilePoint("mootdx", newer, map[string]interface{}{"close": 10.5}),
		}

		got, err := Reconcile(points, rules)
		require.NoError(t, err)
		require.Len(t, got.Points, 1)
		assert.Equal(t, "mootdx", got.Points[0].Source, "IngestTime 晚者胜")
		require.Len(t, got.Conflicts, 1)
		assert.Equal(t, RuleIDFreshness, got.Conflicts[0].RuleID)
	})

	t.Run("规则无法裁决时报错不猜", func(t *testing.T) {
		// 优先级未登记、IngestTime 又打平：两条规则都不给结论 ⇒ 必须报错。
		points := []dataprotocol.UnifiedDataPoint{
			reconcilePoint("tushare", older, map[string]interface{}{"close": 10.4}),
			reconcilePoint("mootdx", older, map[string]interface{}{"close": 10.5}),
		}

		got, err := Reconcile(points, ReconcileRules{})
		require.Error(t, err, "没有优先级与新鲜度依据时必须报错")
		assert.ErrorIs(t, err, ErrConflictUndecidable)
		assert.Empty(t, got.Points, "报错时不得返回半成品")
	})

	t.Run("只登记一半优先级不算依据", func(t *testing.T) {
		rules, err := NewReconcileRules(map[string]int{"tushare": 0}, nil)
		require.NoError(t, err)
		points := []dataprotocol.UnifiedDataPoint{
			reconcilePoint("tushare", older, map[string]interface{}{"close": 10.4}),
			reconcilePoint("eastmoney", older, map[string]interface{}{"close": 10.5}),
		}
		_, err = Reconcile(points, rules)
		assert.ErrorIs(t, err, ErrConflictUndecidable, "未登记的来源不能靠「已登记的赢未登记的」裁决")
	})

	t.Run("同键同值不产生冲突记录", func(t *testing.T) {
		rules, err := NewReconcileRules(map[string]int{"tushare": 0, "mootdx": 1}, nil)
		require.NoError(t, err)
		same := map[string]interface{}{"close": 10.4, "volume": 100}
		points := []dataprotocol.UnifiedDataPoint{
			reconcilePoint("tushare", older, same),
			reconcilePoint("mootdx", newer, map[string]interface{}{"close": 10.4, "volume": 100}),
		}

		got, err := Reconcile(points, rules)
		require.NoError(t, err)
		require.Len(t, got.Points, 1)
		assert.Empty(t, got.Conflicts, "两个源口径一致不是冲突")
		assert.Zero(t, got.Duplicates, "跨源同键不是「重复」，是冗余")
	})

	t.Run("字段级规则覆盖点级胜者", func(t *testing.T) {
		rules, err := NewReconcileRules(
			map[string]int{"tushare": 0, "mootdx": 1},
			[]FieldRule{{Field: "close", Source: "mootdx"}},
		)
		require.NoError(t, err)
		points := []dataprotocol.UnifiedDataPoint{
			reconcilePoint("tushare", older, map[string]interface{}{"close": 10.4, "amount": 1000}),
			reconcilePoint("mootdx", newer, map[string]interface{}{"close": 10.5, "amount": 900}),
		}

		got, err := Reconcile(points, rules)
		require.NoError(t, err)
		require.Len(t, got.Points, 1)
		assert.EqualValues(t, 10.5, got.Points[0].Data["close"], "close 走字段级规则（mootdx）")
		assert.EqualValues(t, 1000, got.Points[0].Data["amount"], "其余字段仍走点级胜者（tushare）")

		require.Len(t, got.Conflicts, 1)
		ruleByField := map[string]string{}
		resultByField := map[string]interface{}{}
		chosenByField := map[string]interface{}{}
		discardedByField := map[string]interface{}{}
		for _, d := range got.Conflicts[0].Differences {
			ruleByField[d.Field] = d.RuleID
			resultByField[d.Field] = d.Result
			chosenByField[d.Field] = d.Chosen
			discardedByField[d.Field] = d.Discarded
		}
		require.Len(t, got.Conflicts[0].Differences, 2, "close 与 amount 两个来源都不同")
		assert.Equal(t, "field:close", ruleByField["close"], "字段级差异必须记字段规则 id")
		assert.Equal(t, RuleIDSourcePriority, ruleByField["amount"])
		assert.EqualValues(t, 10.5, resultByField["close"], "close 的裁决结果是 mootdx 的值")
		assert.EqualValues(t, 10.4, chosenByField["close"], "冲突记录必须留胜者侧原始值")
		assert.EqualValues(t, 10.5, discardedByField["close"], "冲突记录必须留败者侧原始值")
	})

	t.Run("字段级规则的来源缺席时报错", func(t *testing.T) {
		rules, err := NewReconcileRules(nil, []FieldRule{{Field: "close", Source: "mootdx"}})
		require.NoError(t, err)
		points := []dataprotocol.UnifiedDataPoint{
			reconcilePoint("tushare", older, map[string]interface{}{"close": 10.4}),
		}
		_, err = Reconcile(points, rules)
		assert.ErrorIs(t, err, ErrConflictUndecidable, "规则指向的来源不在本批 ⇒ 无法裁决")
	})

	t.Run("字段级规则的来源没给该字段时报错", func(t *testing.T) {
		rules, err := NewReconcileRules(nil, []FieldRule{{Field: "amount", Source: "tushare"}})
		require.NoError(t, err)
		points := []dataprotocol.UnifiedDataPoint{
			reconcilePoint("tushare", older, map[string]interface{}{"close": 10.4}),
		}
		_, err = Reconcile(points, rules)
		assert.ErrorIs(t, err, ErrConflictUndecidable, "规则执行不了不等于回落到默认")
	})

	t.Run("同源重复保留首次并计数", func(t *testing.T) {
		rules, err := NewReconcileRules(nil, nil)
		require.NoError(t, err)
		points := []dataprotocol.UnifiedDataPoint{
			reconcilePoint("tushare", older, map[string]interface{}{"close": 10.4}),
			reconcilePoint("tushare", newer, map[string]interface{}{"close": 99}),
		}

		got, err := Reconcile(points, rules)
		require.NoError(t, err)
		require.Len(t, got.Points, 1, "同源同键只留一条")
		assert.EqualValues(t, 10.4, got.Points[0].Data["close"], "保留首次出现")
		assert.Equal(t, 1, got.Duplicates)
		assert.Empty(t, got.Conflicts, "源内重复不是双源冲突")
	})

	t.Run("可见时刻不同也要留痕", func(t *testing.T) {
		rules, err := NewReconcileRules(map[string]int{"tushare": 0, "mootdx": 1}, nil)
		require.NoError(t, err)
		first := reconcilePoint("tushare", older, map[string]interface{}{"close": 10.4})
		second := reconcilePoint("mootdx", newer, map[string]interface{}{"close": 10.4})
		second.VisibleAt = visibleAtPtr(second.VisibleAt.Add(30 * time.Minute))

		got, err := Reconcile([]dataprotocol.UnifiedDataPoint{first, second}, rules)
		require.NoError(t, err)
		require.Len(t, got.Conflicts, 1, "同值但可见时刻不同仍是冲突")
		require.Len(t, got.Conflicts[0].Differences, 1)
		assert.Equal(t, VisibleAtField, got.Conflicts[0].Differences[0].Field)
	})

	t.Run("一方未填写可见时刻也算不同值", func(t *testing.T) {
		rules, err := NewReconcileRules(map[string]int{"tushare": 0, "mootdx": 1}, nil)
		require.NoError(t, err)
		first := reconcilePoint("tushare", older, map[string]interface{}{"close": 10.4})
		second := reconcilePoint("mootdx", newer, map[string]interface{}{"close": 10.4})
		second.VisibleAt = nil

		got, err := Reconcile([]dataprotocol.UnifiedDataPoint{first, second}, rules)
		require.NoError(t, err)
		require.Len(t, got.Conflicts, 1, "nil（未填写）与有值不是同一个事实，不能比较成相等")
		require.Len(t, got.Conflicts[0].Differences, 1)
		assert.Equal(t, VisibleAtField, got.Conflicts[0].Differences[0].Field)
	})

	t.Run("输入不被修改", func(t *testing.T) {
		rules, err := NewReconcileRules(map[string]int{"tushare": 0, "mootdx": 1}, []FieldRule{{Field: "close", Source: "mootdx"}})
		require.NoError(t, err)
		in := []dataprotocol.UnifiedDataPoint{
			reconcilePoint("tushare", older, map[string]interface{}{"close": 10.4}),
			reconcilePoint("mootdx", newer, map[string]interface{}{"close": 10.5}),
		}
		_, err = Reconcile(in, rules)
		require.NoError(t, err)
		assert.EqualValues(t, 10.4, in[0].Data["close"], "裁决写的是拷贝")
		assert.EqualValues(t, 10.5, in[1].Data["close"])
	})

	t.Run("规则表不合格在登记时红", func(t *testing.T) {
		_, err := NewReconcileRules(map[string]int{" ": 0}, nil)
		assert.ErrorIs(t, err, ErrRuleInvalid, "空来源名")

		_, err = NewReconcileRules(map[string]int{"tushare": -1}, nil)
		assert.ErrorIs(t, err, ErrRuleInvalid, "负优先级")

		_, err = NewReconcileRules(nil, []FieldRule{
			{Field: "close", Source: "mootdx"},
			{Field: "close", Source: "tushare"},
		})
		assert.ErrorIs(t, err, ErrRuleInvalid, "同一字段两条规则")

		_, err = NewReconcileRules(nil, []FieldRule{{Field: "", Source: "mootdx"}})
		assert.ErrorIs(t, err, ErrRuleInvalid, "空字段名")
	})

	t.Run("多键按首次出现顺序输出", func(t *testing.T) {
		rules, err := NewReconcileRules(map[string]int{"tushare": 0, "mootdx": 1}, nil)
		require.NoError(t, err)
		second := reconcilePoint("tushare", older, map[string]interface{}{"close": 1})
		second.Symbol = "000001.SZ"
		points := []dataprotocol.UnifiedDataPoint{
			reconcilePoint("tushare", older, map[string]interface{}{"close": 10.4}),
			second,
		}

		got, err := Reconcile(points, rules)
		require.NoError(t, err)
		require.Len(t, got.Points, 2)
		assert.Equal(t, "600519.SH", got.Points[0].Symbol)
		assert.Equal(t, "000001.SZ", got.Points[1].Symbol)
	})
}
