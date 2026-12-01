package ingest

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion-data/internal/catalog"
)

// baselineQuality 是一批「七项全过」的实测值（各用例只注入单项差异）。
func baselineQuality() QualityMetrics {
	return QualityMetrics{
		MissingRate:          0.001,
		OutlierRate:          0.0001,
		TimestampBreaks:      0,
		AdjustmentMismatches: 0,
		CrossSourceConflicts: 0,
		Coverage:             0.999,
		Latency:              60 * time.Minute,
	}
}

// TestQualityGate 是 D-13（`I-V05.P6` + `I-V16.P5`）在 ingest 侧的门禁：
// 七项各有「单项注入即拒」的用例、全通过返回 nil、拒绝原因含项名与实测值/阈值。
func TestQualityGate(t *testing.T) {
	t.Run("全通过返回 nil", func(t *testing.T) {
		assert.NoError(t, EvaluateQuality("ohlcv_daily:tushare:2026-01-15", baselineQuality()))
	})

	t.Run("七项单项注入即拒", func(t *testing.T) {
		cases := []struct {
			name   string
			item   catalog.QualityItem
			mutate func(*QualityMetrics)
			// wantObserved / wantLimit 是拒绝原因里必须出现的实测值与阈值
			wantObserved string
			wantLimit    string
		}{
			{
				name: "缺失率超阈值", item: catalog.ItemMissingRate,
				mutate:       func(m *QualityMetrics) { m.MissingRate = 0.5 },
				wantObserved: "0.5", wantLimit: "0.01",
			},
			{
				name: "异常率超阈值", item: catalog.ItemOutlier,
				mutate:       func(m *QualityMetrics) { m.OutlierRate = 0.5 },
				wantObserved: "0.5", wantLimit: "0.005",
			},
			{
				name: "时间戳倒退", item: catalog.ItemTimestampMonotonic,
				mutate:       func(m *QualityMetrics) { m.TimestampBreaks = 3 },
				wantObserved: "3", wantLimit: "0",
			},
			{
				name: "复权对不上账本", item: catalog.ItemAdjustmentConsistency,
				mutate:       func(m *QualityMetrics) { m.AdjustmentMismatches = 2 },
				wantObserved: "2", wantLimit: "0",
			},
			{
				name: "跨源冲突没留痕", item: catalog.ItemCrossSourceConsistency,
				mutate:       func(m *QualityMetrics) { m.CrossSourceConflicts = 1 },
				wantObserved: "1", wantLimit: "0",
			},
			{
				name: "覆盖率不足", item: catalog.ItemCoverage,
				mutate:       func(m *QualityMetrics) { m.Coverage = 0.5 },
				wantObserved: "0.5", wantLimit: "0.95",
			},
			{
				name: "延迟超阈值", item: catalog.ItemLatency,
				mutate:       func(m *QualityMetrics) { m.Latency = 72 * time.Hour },
				wantObserved: "259200", wantLimit: "86400",
			},
		}
		require.Len(t, cases, len(catalog.QualityChecklist()), "七项必须逐项覆盖，检查表加项即在此补用例")

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				m := baselineQuality()
				tc.mutate(&m)

				err := EvaluateQuality("ohlcv_daily:tushare:2026-01-15", m)
				require.Error(t, err)
				assert.ErrorIs(t, err, ErrQualityGate)

				var gateErr *QualityGateError
				require.True(t, errors.As(err, &gateErr), "必须是 *QualityGateError")
				require.Len(t, gateErr.Failures, 1, "只注入一项，就只能红一项")
				assert.Equal(t, tc.item, gateErr.Failures[0].Item)

				rule, ok := catalog.QualityRuleFor(tc.item)
				require.True(t, ok)
				msg := err.Error()
				assert.Contains(t, msg, string(tc.item), "拒绝原因必须含项名")
				assert.Contains(t, msg, tc.wantObserved, "拒绝原因必须含实测值")
				assert.Contains(t, msg, tc.wantLimit, "拒绝原因必须含阈值")
				assert.Contains(t, msg, rule.Owner, "拒绝原因必须含 owner（谁去修）")
				assert.Contains(t, msg, "ohlcv_daily:tushare:2026-01-15", "拒绝原因必须含批次")
			})
		}
	})

	t.Run("多项不合格一次全报", func(t *testing.T) {
		m := baselineQuality()
		m.MissingRate = 0.5
		m.Coverage = 0.1

		err := EvaluateQuality("batch-x", m)
		require.Error(t, err)
		var gateErr *QualityGateError
		require.True(t, errors.As(err, &gateErr))
		require.Len(t, gateErr.Failures, 2, "两处都坏就报两处（不 fail-fast）")
		assert.Equal(t, catalog.ItemMissingRate, gateErr.Failures[0].Item, "保持检查表顺序")
		assert.Equal(t, catalog.ItemCoverage, gateErr.Failures[1].Item)
	})

	t.Run("检查表与实测值映射不漂移", func(t *testing.T) {
		// 七项都必须能取到实测值：漏映射会让新项「默认通过」，这正是要防的。
		m := baselineQuality()
		for _, rule := range catalog.QualityChecklist() {
			_, ok := m.observed(rule.Item)
			assert.True(t, ok, "检查项 %s 在 QualityMetrics 里没有对应实测值", rule.Item)
		}
		// 不属于七项的项必须明确取不到，而不是返回 0 让「0 次异常」蒙混过关。
		_, ok := m.observed(catalog.QualityItem("未登记项"))
		assert.False(t, ok)
	})

	t.Run("质量门不改变 GatePoints 既有行为", func(t *testing.T) {
		// 只增不减：加了批次质量门之后，逐点锚点闸门的签名与语义必须原样。
		decl := gateDecl("capital_flow", "trade_date")
		gated, err := GatePoints(decl, []UnifiedDataPoint{gatePoint("600519.SH", map[string]interface{}{
			"trade_date": "2026-01-15",
		})})
		require.NoError(t, err)
		require.Len(t, gated, 1)
		require.NotNil(t, gated[0].VisibleAt)
		assert.Equal(t, time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC), *gated[0].VisibleAt)
	})
}
