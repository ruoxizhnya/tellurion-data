package ingest

// D-16（`I-V16.P3`）四类新资产声明的判据。
//
// 三件事必须同时成立，缺一条这条任务就只是「加了四个空文件」：
//  1. 四类声明能过注册门（声明覆盖 SupportedTypes、枚举合法、锚点可从 schema 推导）；
//  2. 缺合约主数据时入库**报错**，且错误里点名缺失字段（不是一句「缺主数据」）；
//  3. 同名重复注册被拒（后到者不覆盖先到者）。

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

// newAssetAdapters 返回四类新资产的声明面。
func newAssetAdapters() []DataSourceAdapter {
	return []DataSourceAdapter{
		NewOptionsAdapter(),
		NewConvertibleAdapter(),
		NewFuturesAdapter(),
		NewOverseasAdapter(),
	}
}

func declaredTypes(c Connector) []string {
	decls := c.Declarations()
	out := make([]string, 0, len(decls))
	for _, d := range decls {
		out = append(out, d.DataType)
	}
	return out
}

func TestOptionsDeclaration(t *testing.T) {
	t.Run("four new asset declarations pass the registration gate", func(t *testing.T) {
		for _, c := range newAssetAdapters() {
			reg := NewRegistry()
			require.NoError(t, reg.Register(c), "%s 声明必须能过注册门", c.Name())
			require.Equal(t, c.SupportedTypes(), declaredTypes(c),
				"%s 的 SupportedTypes 与 Declarations 必须一一对应", c.Name())
			require.False(t, c.Enabled(), "%s 本轮不发真实请求（Enabled 固定 false）", c.Name())
		}
	})

	t.Run("four new assets are registered by the builtin assembly", func(t *testing.T) {
		reg := NewRegistry()
		require.NoError(t, RegisterConnectors(reg, Transports{}))
		for _, name := range []string{"options", "convertible", "futures", "overseas"} {
			_, err := reg.Get(name)
			require.NoError(t, err, "%s 必须在内置清单里", name)
		}
	})

	t.Run("missing contract master is rejected with the field name", func(t *testing.T) {
		// 期权/可转债/期货：主数据是 contract_id。
		for _, c := range []DataSourceAdapter{NewOptionsAdapter(), NewConvertibleAdapter(), NewFuturesAdapter()} {
			ing, ok := c.(interface{ Ingest([]DataItem) error })
			require.True(t, ok)
			err := ing.Ingest([]DataItem{{Symbol: "10006000.SH", Data: map[string]interface{}{"strike": 3.2}}})
			require.ErrorIs(t, err, ErrContractMasterMissing, "%s 缺 contract_id 必须拒绝入库", c.Name())
			require.Contains(t, err.Error(), "contract_id", "%s 的错误要点名缺失字段", c.Name())
		}

		// 海外：主数据是 symbol + currency，缺 currency 同样拒收。
		err := NewOverseasAdapter().Ingest([]DataItem{{Data: map[string]interface{}{"symbol": "AAPL"}}})
		require.ErrorIs(t, err, ErrContractMasterMissing)
		require.Contains(t, err.Error(), "currency")

		// 主数据齐备时不得报错（否则上面三条只是在拦所有数据）。
		require.NoError(t, NewOptionsAdapter().Ingest([]DataItem{
			{Data: map[string]interface{}{"contract_id": "SSE:10006000"}},
		}))
		require.NoError(t, NewOverseasAdapter().Ingest([]DataItem{
			{Data: map[string]interface{}{"symbol": "AAPL", "currency": "USD"}},
		}))
	})

	t.Run("duplicate registration is rejected", func(t *testing.T) {
		reg := NewRegistry()
		require.NoError(t, reg.Register(NewOptionsAdapter()))
		require.ErrorIs(t, reg.Register(NewOptionsAdapter()), ErrAlreadyRegistered)
	})

	t.Run("fetch stays declaration-only instead of pretending to fetch", func(t *testing.T) {
		for _, c := range newAssetAdapters() {
			_, err := c.Fetch(context.Background(), FetchRequest{DataType: c.SupportedTypes()[0]})
			require.ErrorIs(t, err, ErrUnsupported, "%s 本轮不发真实请求，Fetch 必须显式拒收", c.Name())
			require.ErrorIs(t, c.HealthCheck(context.Background()), ErrUpstreamUnavailable)
		}
	})
}
