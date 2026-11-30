package catalog

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestTier 是 `I-V05.P2` 的门禁：默认 P4、P0~P2 准入、非法分层值登记失败。
func TestTier(t *testing.T) {
	reg := DefaultRegistry()

	// ① 分层缺失默认 P4，且不参与生产（默认放行等于分层不存在）。
	undeclared := Entry{Key: "shadow_asset", Name: "未分层资产"}
	assert.Equal(t, TierP4, undeclared.Tier(), "缺省分层必须是 P4")
	assert.False(t, defaultTierPolicy.Declared("shadow_asset"), "缺省 P4 不等于已声明")
	assert.False(t, undeclared.ProductionEligible(), "缺省 P4 不得进生产")

	// ② 目录里 24 项必须逐项显式分层（不允许靠缺省兜底掩盖漏评估）。
	assert.Empty(t, defaultTierPolicy.MissingTierDeclarations(reg.Keys()),
		"目录里的资产必须显式分层")

	// ③ P0~P2 准入、P3/P4 不准入；分层值必须落在 P0~P4。
	for _, e := range reg.Entries() {
		tier := e.Tier()
		require.True(t, tier.Valid(), "%s 的分层 %q 非法", e.Key, tier)
		switch tier {
		case TierP0, TierP1, TierP2:
			assert.True(t, e.ProductionEligible(), "%s 是 %s，应可进生产", e.Key, tier)
		default:
			assert.False(t, e.ProductionEligible(), "%s 是 %s，不得进生产", e.Key, tier)
		}
	}

	// ④ 非法分层值在登记时即失败，不是等到准入判定才发现。
	_, err := NewTierPolicy(map[string]string{"ohlcv_daily": "P9"})
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrInvalidTier)

	for _, bad := range []string{"", "p0", "P00", "另类"} {
		_, err := ParseTier(bad)
		assert.ErrorIs(t, err, ErrInvalidTier, "ParseTier(%q) 应拒绝", bad)
	}

	// ⑤ 给未登记的资产分层同样拒绝（分层不能凭空造资产）。
	_, err = NewTierPolicy(map[string]string{"shadow_asset": "P0"})
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrUnregistered)

	// ⑥ 合法登记可构造，且缺省键仍按 P4 处理。
	p, err := NewTierPolicy(map[string]string{"ohlcv_daily": "P0"})
	require.NoError(t, err)
	assert.Equal(t, TierP0, p.TierOf("ohlcv_daily"))
	assert.Equal(t, TierP4, p.TierOf("capital_flow"), "未在策略里声明的键走缺省 P4")
}
