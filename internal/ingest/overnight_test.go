package ingest

// D-20（`I-V32.P1`）隔夜指标源与盘前可见性口径的判据。
//
// 这个用例钉三件事：① 四个指标真的齐备（不是「有一个就算」）；② 海外指标的
// 盘前可见性返回「未覆盖」而不是 true/false（ADR-049 D5）；③ 源缺失返回
// 「不可用」——缺失既不是 0，也不是「可见」。

import (
	"sort"
	"testing"

	"github.com/stretchr/testify/require"
)

var overnightWantCodes = []string{OvernightA50, OvernightUSDCNH, OvernightUS10Y, OvernightVIX}

func TestOvernightSource(t *testing.T) {
	registered := map[string]bool{}
	for _, name := range ConnectorNames() {
		registered[name] = true
	}

	t.Run("four indicators are registered and point at builtin sources", func(t *testing.T) {
		inds := OvernightIndicators()
		require.Len(t, inds, len(overnightWantCodes), "隔夜指标必须四个，多一个少一个都算口径变了")

		got := make([]string, 0, len(inds))
		for _, ind := range inds {
			got = append(got, ind.Code)
			require.NotEmpty(t, ind.Name, "%s 缺可读名", ind.Code)
			require.NotEmpty(t, ind.Unit, "%s 缺单位口径", ind.Code)
			require.True(t, registered[ind.Source], "%s 的源 %q 不是已注册的内置 connector", ind.Code, ind.Source)
			require.True(t, ind.Overseas, "%s 是境外指标：本轮四个指标全部海外日历", ind.Code)
		}
		sort.Strings(got)
		want := append([]string{}, overnightWantCodes...)
		sort.Strings(want)
		require.Equal(t, want, got)

		for _, code := range overnightWantCodes {
			ind, err := LookupOvernightIndicator(code)
			require.NoError(t, err)
			require.Equal(t, code, ind.Code)
		}
	})

	t.Run("overseas indicators are not covered premarket never true or false", func(t *testing.T) {
		for _, ind := range OvernightIndicators() {
			state, err := PremarketVisibility(ind, true)
			require.NoError(t, err)
			require.Equal(t, PremarketStateNotCovered, state,
				"%s 是海外指标：盘前只能「未覆盖」（ADR-049 D5 不许拿 ingest_time 当盘前可见）", ind.Code)
			require.NotEqual(t, "true", state)
			require.NotEqual(t, "false", state)
		}
	})

	t.Run("missing source is unavailable rather than visible", func(t *testing.T) {
		for _, ind := range OvernightIndicators() {
			state, err := PremarketVisibility(ind, false)
			require.NoError(t, err)
			require.Equal(t, PremarketStateUnavailable, state, "%s 源缺失时必须是「不可用」", ind.Code)
		}
	})

	t.Run("domestic calendar indicator stays visible", func(t *testing.T) {
		// 三态的第三支：境内日历指标在源可用时就是「可见」。本轮四个指标都在
		// 海外，因此这条用构造项验证状态机本身（不是给某个指标改国籍）。
		state, err := PremarketVisibility(OvernightIndicator{Code: "cn_demo", Overseas: false}, true)
		require.NoError(t, err)
		require.Equal(t, PremarketStateVisible, state)
	})

	t.Run("unknown indicator is rejected instead of silent zero", func(t *testing.T) {
		_, err := LookupOvernightIndicator("nasdaq")
		require.ErrorIs(t, err, ErrUnsupported)
		_, err = PremarketVisibility(OvernightIndicator{}, true)
		require.ErrorIs(t, err, ErrDeclarationInvalid)
	})

	t.Run("three overnight sources declare the indicator_code field", func(t *testing.T) {
		for _, name := range []string{"tushare_macro", "yahoo_finance", "alpha_vantage"} {
			var found bool
			for _, c := range Connectors(Transports{}) {
				if c.Name() != name {
					continue
				}
				for _, dt := range c.SupportedTypes() {
					s, err := c.Schema(dt)
					require.NoError(t, err)
					for _, f := range s.Fields {
						if f.Name != "indicator_code" {
							continue
						}
						require.Equal(t, "string", f.Type)
						require.False(t, f.Required, "indicator_code 非必填：普通行情/宏观序列没有它")
						found = true
					}
				}
			}
			require.True(t, found, "%s 的 wire schema 必须声明可选的 indicator_code（隔夜指标的落库编码）", name)
		}
	})
}
