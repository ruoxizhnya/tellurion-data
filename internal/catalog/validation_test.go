package catalog

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestEntryValidation 覆盖目录行的每一类不合格：缺键/缺名/非法维度/非法覆盖/
// 九列有空/缺口与批次留空/未接入却填了字段。
func TestEntryValidation(t *testing.T) {
	valid := DefaultRegistry().Entries()[0]
	require.NoError(t, valid.Validate(), "基准行应当是合法的")

	cases := []struct {
		name   string
		mutate func(*Entry)
	}{
		{"缺 Key", func(e *Entry) { e.Key = " " }},
		{"缺 Name", func(e *Entry) { e.Name = "" }},
		{"非法维度", func(e *Entry) { e.Dimension = "第四维度" }},
		{"非法覆盖状态", func(e *Entry) { e.Coverage = "已上线" }},
		{"九列有空", func(e *Entry) { e.SLO = "" }},
		{"缺口列留空", func(e *Entry) { e.Gap = "" }},
		{"批次列留空", func(e *Entry) { e.Batch = "" }},
		{"未接入却填了字段", func(e *Entry) { e.Coverage = CoverageMissing }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := valid
			tc.mutate(&e)
			assert.ErrorIs(t, e.Validate(), ErrIncompleteEntry)
		})
	}
}

// TestCatalogVocabulary 覆盖维度/覆盖状态/分层的取值词表与访问器。
func TestCatalogVocabulary(t *testing.T) {
	dims := KnownDimensions()
	require.Len(t, dims, 6)
	for _, d := range dims {
		assert.True(t, d.Valid(), "维度 %q 应当合法", d)
	}
	assert.False(t, Dimension("第四维度").Valid())
	assert.Equal(t, len(knownDimensions), dimensionRank("第四维度"), "未知维度排最后")

	assert.True(t, CoverageCovered.Valid())
	assert.True(t, CoveragePartial.Valid())
	assert.True(t, CoverageMissing.Valid())
	assert.False(t, Coverage("已上线").Valid())

	tiers := KnownTiers()
	require.Len(t, tiers, 5)
	for _, k := range tiers {
		assert.True(t, k.Valid(), "分层 %q 应当合法", k)
	}
}

// TestCostHelpers 覆盖账本合计、类别取值、以及构造失败的两条路径。
func TestCostHelpers(t *testing.T) {
	ledger, err := DefaultLedger()
	require.NoError(t, err)

	var sum float64
	for _, e := range ledger.Entries() {
		sum += e.Total()
	}
	assert.InDelta(t, sum, ledger.Total(), 1e-9, "账本合计必须等于逐行合计之和")

	entry := ledger.Entries()[0]
	for _, kind := range KnownCostKinds() {
		_, ok := entry.Amount(kind)
		assert.True(t, ok)
	}
	_, ok := entry.Amount("税金")
	assert.False(t, ok, "未知成本类别必须不认")

	// 延迟档位越界：构造失败而不是落到某个默认档。
	_, err = BuildLedger(DefaultUnitPrice(), []CostInput{{Asset: "ohlcv_daily", Budget: 100, LatencyTier: 9}})
	assert.ErrorIs(t, err, ErrIncompleteEntry)

	// 未登记资产：计价前就拒。
	_, err = BuildLedger(DefaultUnitPrice(), []CostInput{{Asset: "shadow_asset", Budget: 100}})
	assert.ErrorIs(t, err, ErrUnregistered)

	// 超出预算但未批准的 Check 必须报错，非超预算的不报。
	require.ErrorIs(t, CostEntry{Asset: "ohlcv_daily", Ingest: 10, Budget: 5}.Check(), ErrApprovalRequired)
	require.NoError(t, CostEntry{Asset: "ohlcv_daily", Ingest: 1, Budget: 5}.Check())
}

// TestTierPolicyHelpers 覆盖分层策略的缺省与缺登记识别。
func TestTierPolicyHelpers(t *testing.T) {
	p := mustTierPolicy()
	assert.NotEmpty(t, p.MissingTierDeclarations([]string{"ohlcv_daily", "shadow_asset"}),
		"未声明的键必须被点名")
	assert.Empty(t, p.MissingTierDeclarations(DefaultRegistry().Keys()))

	// P2 是允许进生产的最低层（边界必须包含）。
	assert.True(t, Entry{Key: "macro_series"}.ProductionEligible(), "P2 应可进生产")
	assert.False(t, Entry{Key: "global_ohlcv"}.ProductionEligible(), "P3 不得进生产")
}
