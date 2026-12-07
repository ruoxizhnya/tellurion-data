package universe_test

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	research "github.com/ruoxizhnya/tellurion-contracts/research"

	"tellurion-data/internal/universe"
)

// fixture50 是 E-V44-2 的 50 票研究夹具（20 只退市 + 30 只存续）。
//
// 它必须始终保留 retrospective_replay / research_only / pit_assertion=not_asserted：
// 显式名单是事后构造的研究夹具，不是历史 Universe PIT 合格，也不是预注册。
func fixture50(t *testing.T) []byte {
	t.Helper()
	raw, err := os.ReadFile("testdata/universe_50.json")
	require.NoError(t, err)
	return raw
}

func parsedFixture(t *testing.T) universe.CanonicalSpec {
	t.Helper()
	cs, err := universe.Parse(fixture50(t))
	require.NoError(t, err)
	return cs
}

// TestFixture50_RegistersRetrospectiveResearchOnly 钉住夹具的诚实口径与形状。
func TestFixture50_RegistersRetrospectiveResearchOnly(t *testing.T) {
	cs := parsedFixture(t)

	assert.Equal(t, "ev44-2-replay", cs.Spec.UniverseID)
	assert.Equal(t, research.VersionV1, cs.Spec.Version)
	assert.Equal(t, research.MembershipExplicitSymbols, cs.Spec.MembershipRule)
	assert.Equal(t, research.PITNotAsserted, cs.Spec.PITAssertion)
	assert.Equal(t, research.RegistrationRetrospectiveReplay, cs.Spec.RegistrationMode)
	assert.Equal(t, research.EvidenceResearchOnly, cs.Spec.EvidenceEligibility)
	assert.Equal(t, "2025-01-02", cs.Spec.EffectiveStart)
	assert.Equal(t, "2026-11-13", cs.Spec.EffectiveEnd)
	require.Len(t, cs.Spec.Symbols, 50)
	require.Len(t, cs.Spec.Members, 50)

	delisted := 0
	for _, m := range cs.Spec.Members {
		if m.DelistedOn != nil {
			delisted++
			assert.NotEmpty(t, m.ListedOn, "%s 必须有上市日", m.Symbol)
			assert.NotEmpty(t, m.SourceRef, "%s 必须有逐票来源", m.Symbol)
			assert.NotEmpty(t, m.InclusionReason, "%s 必须有逐票入选原因", m.Symbol)
		}
	}
	assert.Equal(t, 20, delisted, "夹具必须是 20 只退市 + 30 只存续")
	assert.Equal(t, cs.Spec.ContentHash, cs.Hash, "解析成功即声称 hash 与重算值一致")

	// 读回（canonical TEXT + hash）必须逐字节回环。
	decoded, err := universe.Decode(cs.Canonical, cs.Hash)
	require.NoError(t, err)
	assert.Equal(t, cs.Canonical, decoded.Canonical)
	assert.Equal(t, cs.Hash, decoded.Hash)
}

// fixtureGoldenHash 是 50 票夹具的 canonical 内容指纹。
//
// 它是**同一份字节**在 contracts 的 `tellurion.research.universe_spec/v1`
// 域标签与 canonical 编码下的产物：夹具被手改（哪怕只多一个空格/改一个日期）
// 而没重算 hash 就会红；契约侧合法地升版编码则本常量必须随版本重算——这正是
// 「换编码 = 换域标签 = 新 hash 语义」的可执行提醒。
const fixtureGoldenHash = "47e32f6bc53c24be229b0f575af7baa202dab347b1602a204db6bd9846e0d3f3"

// TestFixture50_CanonicalGolden 钉住 canonical 与 hash 的逐字节结果。
func TestFixture50_CanonicalGolden(t *testing.T) {
	cs := parsedFixture(t)
	assert.Equal(t, fixtureGoldenHash, cs.Hash, "夹具 canonical/hash 漂移：改夹具必须重算 hash，换编码必须升域标签")

	// canonical 必须是无结构性空白的 JSON 且不含 content_hash（hash 是派生值）。
	for _, structural := range []string{"\n", "\t", "\r", `", `, `": `} {
		assert.NotContains(t, cs.Canonical, structural,
			"canonical 不允许多余空白（值内部的空格属于字符串内容，不在此列）")
	}
	assert.NotContains(t, cs.Canonical, "content_hash",
		"content_hash 不进 canonical（否则 hash 自引用）")
	assert.Contains(t, cs.Canonical, `"symbols":["000001.SZ"`,
		"symbols 必须升序（canonical 排序而非保持声明顺序）")
}

// TestSymbolsOrderAndDuplicates：数组排序稳定 + 重复 symbol 是身份歧义（拒）。
func TestSymbolsOrderAndDuplicates(t *testing.T) {
	raw := fixture50(t)
	var spec research.UniverseSpec
	require.NoError(t, json.Unmarshal(raw, &spec))

	// 反向排列 symbols 与 members：canonical 会重新排序，字节必须与原夹具完全一致。
	spec.Symbols = reversed(spec.Symbols)
	for i, j := 0, len(spec.Members)-1; i < j; i, j = i+1, j-1 {
		spec.Members[i], spec.Members[j] = spec.Members[j], spec.Members[i]
	}
	hash, err := spec.Hash()
	require.NoError(t, err)
	spec.ContentHash = hash
	reordered, err := json.Marshal(spec)
	require.NoError(t, err)
	cs, err := universe.Parse(reordered)
	require.NoError(t, err, "乱序输入必须合法：canonical 自己排序")
	assert.Equal(t, parsedFixture(t).Canonical, cs.Canonical,
		"同一集合的乱序声明必须得到逐字节相同的 canonical")
	assert.Equal(t, fixtureGoldenHash, cs.Hash)

	// 重复 symbol（members 与 symbols 都重复）⇒ 成员身份歧义，拒。
	spec = research.UniverseSpec{}
	require.NoError(t, json.Unmarshal(raw, &spec))
	spec.Symbols = append(spec.Symbols, spec.Symbols[0])
	spec.Members = append(spec.Members, spec.Members[0])
	spec.ContentHash = strings.Repeat("a", 64)
	duplicated, err := json.Marshal(spec)
	require.NoError(t, err)
	_, err = universe.Parse(duplicated)
	require.ErrorIs(t, err, universe.ErrInvalidSpec)
}

// reversed 返回倒序副本。
func reversed(in []string) []string {
	out := make([]string, len(in))
	for i := range in {
		out[i] = in[len(in)-1-i]
	}
	return out
}

// TestUniverseSpecHashMismatch 是破坏验证 1：改字节但不换 hash ⇒ 拒绝。
func TestUniverseSpecHashMismatch(t *testing.T) {
	raw := fixture50(t)
	tampered := strings.Replace(string(raw), "ev44-2-replay", "ev44-2-replay-x", 1)
	require.NotEqual(t, string(raw), tampered, "前提：夹具里必须能改到 universe_id")

	_, err := universe.Parse([]byte(tampered))
	require.ErrorIs(t, err, universe.ErrHashMismatch,
		"字节改动但 content_hash 不换 ⇒ 必须 hash_mismatch，不得接受")

	// 直接改声称的 hash 也必须拒（不是「客户端自报通过」）。
	bad := strings.Replace(string(raw), parsedFixture(t).Hash, strings.Repeat("0", 64), 1)
	_, err = universe.Parse([]byte(bad))
	require.ErrorIs(t, err, universe.ErrHashMismatch)
}

// TestUniverseSpecUnknownField 是严格解码：多带一个字段 ⇒ unknown_field。
func TestUniverseSpecUnknownField(t *testing.T) {
	raw := fixture50(t)
	// 在顶层对象末尾插一个未登记字段（hash 不重算，但严格解码会先拒）。
	tampered := strings.Replace(string(raw), "\n}", ",\n  \"dynamic_screening\": true\n}", 1)
	_, err := universe.Parse([]byte(tampered))
	require.ErrorIs(t, err, universe.ErrUnknownField)
	assert.Contains(t, err.Error(), "dynamic_screening", "错误必须点名未知字段")
}

// TestUniverseSpecUnknownEnum 是冻结词表：不认识的枚举 ⇒ unknown_enum。
func TestUniverseSpecUnknownEnum(t *testing.T) {
	raw := fixture50(t)
	tampered := strings.Replace(string(raw), `"membership_rule": "explicit_symbols"`,
		`"membership_rule": "dynamic_screen"`, 1)
	_, err := universe.Parse([]byte(tampered))
	require.ErrorIs(t, err, universe.ErrUnknownEnum)

	tampered = strings.Replace(string(raw), `"pit_assertion": "not_asserted"`,
		`"pit_assertion": "pit_certified"`, 1)
	_, err = universe.Parse([]byte(tampered))
	require.ErrorIs(t, err, universe.ErrUnknownEnum,
		"PIT 声明只能是 not_asserted；自称 pit_certified 必须拒")
}

// TestUniverseSpecVersionRejected：M0 只接受 v1。
func TestUniverseSpecVersionRejected(t *testing.T) {
	raw := fixture50(t)
	tampered := strings.Replace(string(raw), `"version": "v1"`, `"version": "v2"`, 1)
	_, err := universe.Parse([]byte(tampered))
	require.ErrorIs(t, err, universe.ErrInvalidVersion)
}

// TestDecodeIntegrity：库内 canonical 被改坏（hash 对不上）⇒ 500 级完整性失败。
func TestDecodeIntegrity(t *testing.T) {
	cs := parsedFixture(t)
	tampered := strings.Replace(cs.Canonical, "ev44-2-replay", "evil-2-replay", 1)
	require.NotEqual(t, cs.Canonical, tampered)

	_, err := universe.Decode(tampered, cs.Hash)
	require.ErrorIs(t, err, universe.ErrIntegrity,
		"库内 canonical 被改坏是 500 级完整性失败，不是调用方的 hash_mismatch")

	rec := universe.NewRecord(cs)
	rec.RegistrationMode = "prospective"
	_, err = universe.ValidateRecord(rec)
	require.ErrorIs(t, err, universe.ErrIntegrity,
		"派生列与 canonical 不一致不得被读成合法版本")
}

// TestUniverseResolutionRetrospectiveNotPIT：解析恒回研究口径，不得冒充 PIT。
func TestUniverseResolutionRetrospectiveNotPIT(t *testing.T) {
	cs := parsedFixture(t)
	res, err := universe.Resolve(cs, day(t, "2025-01-02"), nil)
	require.NoError(t, err)

	assert.Equal(t, string(research.RegistrationRetrospectiveReplay), res.RegistrationMode)
	assert.Equal(t, string(research.EvidenceResearchOnly), res.EvidenceEligibility)
	assert.Equal(t, string(research.PITNotAsserted), res.PITAssertion)
	assert.False(t, res.PITEligible, "显式 symbols 不得自动置 PIT 合格")
	assert.Equal(t, universe.ResolutionOK, res.Status)
	assert.Zero(t, res.UnavailableCount)
	// 2025-01-02：只有 600007.SH 已在有效区间开始前退市，其余 49 只在市。
	require.Len(t, res.Symbols, 49)
	assert.NotContains(t, res.Symbols, "600007.SH")

	for _, m := range res.Members {
		if m.Symbol == "600007.SH" {
			assert.Equal(t, universe.MemberDelisted, m.Status)
			assert.False(t, m.Included)
		}
	}
}

// TestDelistedMembership 钉住退市边界：退市日当天仍算在市，次日剔除；
// 退市后不得伪造成交（included=false）。
func TestDelistedMembership(t *testing.T) {
	cs := parsedFixture(t)

	before, err := universe.Resolve(cs, day(t, "2026-11-02"), nil)
	require.NoError(t, err)
	assert.Contains(t, symbolStatus(before), "600003.SH")
	assert.Equal(t, universe.MemberIncluded, symbolStatus(before)["600003.SH"],
		"退市日当天仍算在市（与 market.stocks 闭区间口径一致）")

	after, err := universe.Resolve(cs, day(t, "2026-11-03"), nil)
	require.NoError(t, err)
	assert.NotContains(t, after.Symbols, "600003.SH")
	assert.Equal(t, universe.MemberDelisted, symbolStatus(after)["600003.SH"],
		"退市次日必须剔除，且状态是已知退市（不是缺数据）")
	assert.Equal(t, universe.ResolutionOK, after.Status,
		"已知退市是正常判定，不是 incomplete")
}

// TestDelistedOnEffectiveEndStillIncluded：effective_end 当天退市的票仍可入选。
func TestDelistedOnEffectiveEndStillIncluded(t *testing.T) {
	cs := parsedFixture(t)
	res, err := universe.Resolve(cs, day(t, "2026-11-13"), nil)
	require.NoError(t, err)
	assert.Contains(t, res.Symbols, "600005.SH")
	assert.Equal(t, universe.MemberIncluded, symbolStatus(res)["600005.SH"])
}

// TestMissingListingDataUnavailable 是「缺 listing 数据给不可判」：
// 传入非 nil 空窗口 ⇒ 所有票 unavailable、symbols 为空、整体 incomplete。
func TestMissingListingDataUnavailable(t *testing.T) {
	cs := parsedFixture(t)
	res, err := universe.Resolve(cs, day(t, "2025-01-02"), map[string]universe.MarketWindow{})
	require.NoError(t, err)

	assert.Equal(t, universe.ResolutionIncomplete, res.Status)
	assert.Equal(t, 50, res.UnavailableCount)
	assert.Empty(t, res.Symbols, "缺 listing 数据不得默认放行")
	for _, m := range res.Members {
		assert.Equal(t, universe.MemberUnavailable, m.Status)
		assert.False(t, m.Included)
		assert.NotEmpty(t, m.UnavailableReason)
	}
}

// TestMarketWindowMismatchUnavailable：市场窗口与登记窗口不一致同样不可判。
func TestMarketWindowMismatchUnavailable(t *testing.T) {
	cs := parsedFixture(t)
	windows := fullFixtureWindows(t)

	// 篡改一只票的上市日：不能拿 spec 的断言覆盖市场事实，也不能默认放行。
	windows["000001.SZ"] = universe.MarketWindow{
		Symbol:   "000001.SZ",
		ListDate: day(t, "2010-01-01"),
	}
	res, err := universe.Resolve(cs, day(t, "2025-01-02"), windows)
	require.NoError(t, err)
	assert.Equal(t, universe.MemberUnavailable, symbolStatus(res)["000001.SZ"])
	assert.NotContains(t, res.Symbols, "000001.SZ")
	assert.Equal(t, 1, res.UnavailableCount)
	assert.Equal(t, universe.ResolutionIncomplete, res.Status)

	// spec 说未退市、市场却说已退市：这是最危险的方向，必须不可判。
	delisted := day(t, "2024-12-01")
	windows["000001.SZ"] = universe.MarketWindow{Symbol: "000001.SZ", ListDate: day(t, "1991-04-03"), DelistDate: &delisted}
	res, err = universe.Resolve(cs, day(t, "2025-01-02"), windows)
	require.NoError(t, err)
	assert.Equal(t, universe.MemberUnavailable, symbolStatus(res)["000001.SZ"])
	assert.NotContains(t, res.Symbols, "000001.SZ")
}

// TestAsOfOutOfRange：生效区间外不猜版本。
func TestAsOfOutOfRange(t *testing.T) {
	cs := parsedFixture(t)
	_, err := universe.Resolve(cs, day(t, "2025-01-01"), nil)
	require.ErrorIs(t, err, universe.ErrAsOfOutOfRange)

	_, err = universe.Resolve(cs, day(t, "2026-11-14"), nil)
	require.ErrorIs(t, err, universe.ErrAsOfOutOfRange)
}

// TestZeroAsOfRejected：零值 as_of 不折成「今天」。
func TestZeroAsOfRejected(t *testing.T) {
	cs := parsedFixture(t)
	_, err := universe.Resolve(cs, time.Time{}, nil)
	require.ErrorIs(t, err, universe.ErrInvalidAsOf)
}

// fullFixtureWindows 把夹具的 50 票窗口转成市场窗口（与 spec 完全一致）。
func fullFixtureWindows(t *testing.T) map[string]universe.MarketWindow {
	t.Helper()
	cs := parsedFixture(t)
	out := make(map[string]universe.MarketWindow, len(cs.Spec.Members))
	for _, m := range cs.Spec.Members {
		win := universe.MarketWindow{Symbol: m.Symbol, ListDate: day(t, m.ListedOn)}
		if m.DelistedOn != nil {
			d := day(t, *m.DelistedOn)
			win.DelistDate = &d
		}
		out[m.Symbol] = win
	}
	return out
}

func symbolStatus(res universe.Resolution) map[string]universe.MemberStatus {
	out := make(map[string]universe.MemberStatus, len(res.Members))
	for _, m := range res.Members {
		out[m.Symbol] = m.Status
	}
	return out
}

func day(t *testing.T, value string) time.Time {
	t.Helper()
	d, err := time.Parse("2006-01-02", value)
	require.NoError(t, err)
	return d
}
