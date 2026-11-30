package catalog

import (
	"encoding/csv"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// evidenceCostLedger 是 E-V05-3 的交付产物路径（相对仓根）。
const evidenceCostLedger = "reports/v2/E-V05-3/cost-ledger.csv"

// TestCostLedger 是 `I-V05.P4` 的门禁：四项齐全、超预算需批准、CSV 列固定。
func TestCostLedger(t *testing.T) {
	ledger, err := DefaultLedger()
	require.NoError(t, err)
	entries := ledger.Entries()

	// ① 账本行 = 目录 24 项，不多不少（账本不能凭空造资产，也不能漏项）。
	require.Len(t, KnownCostKinds(), 4, "成本必须是四类")
	keys := make(map[string]bool, len(entries))
	for _, e := range entries {
		keys[e.Asset] = true
	}
	for _, k := range DefaultRegistry().Keys() {
		assert.True(t, keys[k], "目录资产 %s 必须有成本行", k)
	}
	assert.Len(t, entries, RequiredAssetCount)

	// ② 四项齐全：每行四类成本都取得到值，合计 = 四项之和（逐行对账）。
	for _, e := range entries {
		var sum float64
		for _, kind := range KnownCostKinds() {
			v, ok := e.Amount(kind)
			require.True(t, ok, "%s 的%s成本缺失", e.Asset, kind)
			assert.GreaterOrEqual(t, v, 0.0, "%s 的%s成本为负", e.Asset, kind)
			sum += v
		}
		assert.InDelta(t, sum, e.Total(), 1e-9, "%s 合计与四项之和不一致", e.Asset)
	}

	// ③ 超预算条目必须返回「需批准」，且整本账 Check 必须失败（不静默通过）。
	pending := ledger.Approvals()
	require.NotEmpty(t, pending, "默认账本至少要有一条超预算项（否则拦截规则没有被验证）")
	for _, e := range entries {
		if e.Status() == CostRequiresApproval {
			err := e.Check()
			require.Error(t, err)
			assert.ErrorIs(t, err, ErrApprovalRequired)
			assert.True(t, e.OverBudget())
			continue
		}
		assert.NoError(t, e.Check(), "%s 不该拦", e.Asset)
	}
	require.Error(t, ledger.Check())
	assert.ErrorIs(t, ledger.Check(), ErrApprovalRequired)

	// ④ 已显式批准的超预算项不再拦（批准是唯一出口）。
	approved := CostEntry{Asset: "realtime_quote", Ingest: 2000, Budget: 1000, Approved: true}
	assert.Equal(t, CostApproved, approved.Status())
	assert.NoError(t, approved.Check())

	// ⑤ 未接入的资产不得被读成「在预算内」。
	missing, ok := ledgerEntry(entries, "options_iv")
	require.True(t, ok)
	assert.Equal(t, CostNotConnected, missing.Status())

	// ⑥ 登记校验：未登记资产、负成本、零预算、重复行都必须失败。
	_, err = NewLedger([]CostEntry{{Asset: "shadow_asset", Ingest: 1, Budget: 1}})
	require.ErrorIs(t, err, ErrUnregistered)
	_, err = NewLedger([]CostEntry{{Asset: "ohlcv_daily", Ingest: -1, Budget: 1}})
	require.ErrorIs(t, err, ErrNegativeCost)
	_, err = NewLedger([]CostEntry{{Asset: "ohlcv_daily", Ingest: 1}})
	require.ErrorIs(t, err, ErrBudgetNotSet)
	_, err = NewLedger([]CostEntry{
		{Asset: "ohlcv_daily", Ingest: 1, Budget: 1},
		{Asset: "ohlcv_daily", Ingest: 2, Budget: 1},
	})
	require.ErrorIs(t, err, ErrDuplicateAsset)

	// ⑦ CSV：列固定七列、表头 + 24 行、无空单元格。
	rows, err := csv.NewReader(strings.NewReader(ledger.CSV())).ReadAll()
	require.NoError(t, err)
	require.Len(t, rows, RequiredAssetCount+1, "cost-ledger.csv 应为表头 + 24 行")
	require.Equal(t, costCSVHeader, rows[0], "账本列头必须固定为 资产/采集/维护/延迟/存储/合计/是否超预算")
	for i, row := range rows[1:] {
		require.Len(t, row, len(costCSVHeader), "第 %d 行列数不符", i+2)
		for j, cell := range row {
			assert.NotEmpty(t, strings.TrimSpace(cell), "第 %d 行第 %d 列为空", i+2, j+1)
		}
	}

	// ⑧ 入库账本必须与默认计价口径渲染结果逐字节一致（改价不重生成即红）。
	committed, err := os.ReadFile(filepath.Join(catalogRepoRoot(t), evidenceCostLedger))
	require.NoError(t, err, "缺少证据产物 %s", evidenceCostLedger)
	assert.Equal(t, ledger.CSV(), string(committed),
		"%s 与 DefaultLedger() 漂移：改单价/用量后必须重生成账本再提交", evidenceCostLedger)
}

// ledgerEntry 按资产键取账本行。
func ledgerEntry(entries []CostEntry, asset string) (CostEntry, bool) {
	for _, e := range entries {
		if e.Asset == asset {
			return e, true
		}
	}
	return CostEntry{}, false
}
