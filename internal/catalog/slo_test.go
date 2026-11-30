package catalog

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestSLOWidth 是 D-13（`I-V16.P5`）在 catalog 侧的门禁：
// 七项统一检查表齐备、四类 SLO 齐备、未接入资产标「未接入」而不是默认通过。
func TestSLOWidth(t *testing.T) {
	t.Run("统一检查表七项齐备且口径完整", func(t *testing.T) {
		table := QualityChecklist()
		require.Len(t, table, 7, "五项质量 + 两项时效")

		want := []QualityItem{
			ItemMissingRate, ItemOutlier, ItemTimestampMonotonic,
			ItemAdjustmentConsistency, ItemCrossSourceConsistency,
			ItemCoverage, ItemLatency,
		}
		seen := map[QualityItem]bool{}
		for i, rule := range table {
			assert.Equal(t, want[i], rule.Item, "第 %d 项顺序漂移", i+1)
			assert.True(t, rule.Direction.Valid(), "%s 的方向非法", rule.Item)
			assert.NotEmpty(t, rule.Unit, "%s 缺单位", rule.Item)
			assert.NotEmpty(t, rule.Owner, "%s 缺 owner", rule.Item)
			assert.NotEmpty(t, rule.Scope, "%s 缺口径说明", rule.Item)
			assert.GreaterOrEqual(t, rule.Limit, 0.0, "%s 阈值不得为负", rule.Item)
			assert.False(t, seen[rule.Item], "%s 重复登记", rule.Item)
			seen[rule.Item] = true
		}

		// 返回的是拷贝：调用方改不动包级表。
		table[0].Limit = 123
		again, ok := QualityRuleFor(ItemMissingRate)
		require.True(t, ok)
		assert.NotEqual(t, 123.0, again.Limit, "QualityChecklist 必须返回拷贝")
	})

	t.Run("四类 SLO 是检查表的子集", func(t *testing.T) {
		items := SLOItems()
		require.Len(t, items, 4)
		assert.Equal(t, []QualityItem{ItemCoverage, ItemLatency, ItemMissingRate, ItemOutlier}, items)
		for _, item := range items {
			_, ok := QualityRuleFor(item)
			assert.True(t, ok, "SLO 项 %s 必须是统一检查表的一项", item)
		}
	})

	t.Run("24 项资产都有四类目标且连接状态与覆盖一致", func(t *testing.T) {
		summary := AllSLOSummary()
		require.Len(t, summary, RequiredAssetCount)

		notConnected := 0
		for _, s := range summary {
			entry, ok := Lookup(s.Key)
			require.True(t, ok, "%s 必须在目录里", s.Key)
			assert.Equal(t, entry.Coverage != CoverageMissing, s.Connected, "%s 的连接状态与覆盖列不一致", s.Key)
			assert.Equal(t, entry.Tier(), s.Tier, "%s 的分层与分层策略不一致", s.Key)
			assert.NotEmpty(t, s.Owner, "%s 缺 owner", s.Key)
			for _, item := range SLOItems() {
				target, ok := s.Targets.For(item)
				assert.True(t, ok, "%s 缺 %s 目标", s.Key, item)
				assert.GreaterOrEqual(t, target, 0.0, "%s 的 %s 目标为负", s.Key, item)
			}
			if !s.Connected {
				notConnected++
			}
		}
		assert.Positive(t, notConnected, "目录里必须有未接入资产，否则「未接入不默认通过」这条无从验证")
	})

	t.Run("未接入资产的 SLO 一律未接入且不准入", func(t *testing.T) {
		slo, err := AssetSLO("margin_trading")
		require.NoError(t, err)
		require.False(t, slo.Connected, "两融尚未接入")

		// 即使实测值漂亮，也不得读成达标：没数据就没有覆盖率。
		perfect := SLOObservation{Coverage: 1, LatencySeconds: 0, MissingRate: 0, OutlierRate: 0}
		for _, st := range slo.Evaluate(perfect) {
			assert.Equal(t, SLONotConnected, st.Status, "%s 不得判成达标", st.Item)
		}
		err = slo.Check(perfect)
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrSLONotConnected)
	})

	t.Run("已接入资产达标可准入", func(t *testing.T) {
		slo, err := AssetSLO("ohlcv_daily")
		require.NoError(t, err)
		require.True(t, slo.Connected)

		obs := SLOObservation{Coverage: 0.995, LatencySeconds: 6 * 60 * 60, MissingRate: 0.0001, OutlierRate: 0.0001}
		statuses := slo.Evaluate(obs)
		require.Len(t, statuses, 4)
		for _, st := range statuses {
			assert.Equal(t, SLOAchieved, st.Status, "%s 应当达标（实测 %v / 目标 %v）", st.Item, st.Observed, st.Target)
		}
		assert.NoError(t, slo.Check(obs))
	})

	t.Run("任一项未达即不准入且原因含项名与实测/目标", func(t *testing.T) {
		slo, err := AssetSLO("ohlcv_daily")
		require.NoError(t, err)
		obs := SLOObservation{Coverage: 0.5, LatencySeconds: 6 * 60 * 60, MissingRate: 0.0001, OutlierRate: 0.0001}

		var missed []SLOItemStatus
		for _, st := range slo.Evaluate(obs) {
			if st.Status == SLOMissed {
				missed = append(missed, st)
			}
		}
		require.Len(t, missed, 1, "只有覆盖率一项未达")
		assert.Equal(t, ItemCoverage, missed[0].Item)
		assert.InDelta(t, 0.5, missed[0].Observed, 1e-9)
		assert.InDelta(t, slo.Targets.Coverage, missed[0].Target, 1e-9)

		err = slo.Check(obs)
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrSLOMissed)
		assert.Contains(t, err.Error(), string(ItemCoverage), "拒绝原因必须点名项")
		assert.Contains(t, err.Error(), "0.5", "拒绝原因必须含实测值")
		assert.Contains(t, err.Error(), "0.99", "拒绝原因必须含阈值")
	})

	t.Run("等于阈值算达标", func(t *testing.T) {
		slo, err := AssetSLO("ohlcv_daily")
		require.NoError(t, err)
		obs := SLOObservation{
			Coverage:       slo.Targets.Coverage,
			LatencySeconds: slo.Targets.LatencySeconds,
			MissingRate:    slo.Targets.MissingRate,
			OutlierRate:    slo.Targets.OutlierRate,
		}
		assert.NoError(t, slo.Check(obs), "边界值必须算达标（否则阈值写法与口径不一致）")
	})

	t.Run("分层越高目标越紧", func(t *testing.T) {
		p0 := sloTargetsByTier[TierP0]
		p4 := sloTargetsByTier[TierP4]
		assert.GreaterOrEqual(t, p0.Coverage, p4.Coverage, "P0 的覆盖率目标不得低于 P4")
		assert.LessOrEqual(t, p0.LatencySeconds, p4.LatencySeconds, "P0 的延迟目标不得宽于 P4")
		assert.LessOrEqual(t, p0.MissingRate, p4.MissingRate, "P0 的缺失率目标不得宽于 P4")
		assert.LessOrEqual(t, p0.OutlierRate, p4.OutlierRate, "P0 的异常率目标不得宽于 P4")
	})

	t.Run("未登记资产取 SLO 直接拒", func(t *testing.T) {
		_, err := AssetSLO("shadow_asset")
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrUnregistered)
	})
}
