package ingest

// 本文件是单位门的**启用态**回归：真栈上 data-service 的形态是
// `Transports` 全齐（TUSHARE_TOKEN 有值 ⇒ Tushare 传输非 nil；东财客户端
// 恒非 nil；Alpha Vantage key 有值），此时所有 connector 都走 `enabled=true`
// 分支——第三态（必填数值列未声明单位）会直接让进程拒起。
//
// 2026-12-08 真栈实测到的事故：`tushare_macro.macro_series.value` 是必填
// float 却未声明单位，`TUSHARE_TOKEN` 有值就拒起，data-service 起不来。
// 既有 `registerAll(t, Transports{})` 是**关闸态**，只记 warning，所以 CI
// 一直是绿的——本用例补的正是这条缝。

import (
	"context"
	"testing"

	"github.com/ruoxizhnya/tellurion-contracts/domain"
	"github.com/ruoxizhnya/tellurion-contracts/domain/market"
	"github.com/stretchr/testify/require"
)

// stubTushareTransport 只满足接口，不取数（单位门只看声明，不看取数）。
type stubTushareTransport struct{}

func (stubTushareTransport) FetchStocks(context.Context, string, string) ([]market.Stock, error) {
	return nil, nil
}

func (stubTushareTransport) FetchDailyOHLCV(context.Context, string, string, string) ([]market.OHLCV, error) {
	return nil, nil
}

func (stubTushareTransport) FetchDailyOHLCVWithBaseline(context.Context, string, string, string, string) ([]market.OHLCV, error) {
	return nil, nil
}

func (stubTushareTransport) FetchFundamentals(context.Context, string, string) ([]market.Fundamental, error) {
	return nil, nil
}

func (stubTushareTransport) MacroIndicators() []string { return nil }

func (stubTushareTransport) FetchMacroIndicators(context.Context, ...string) ([]domain.MacroSeries, error) {
	return nil, nil
}

func (stubTushareTransport) ProbeMacro(context.Context, string) error { return nil }

func (stubTushareTransport) FetchDailyBasic(context.Context, string) ([]domain.MarketActivity, error) {
	return nil, nil
}

func (stubTushareTransport) ProbeDailyBasic(context.Context, string) error { return nil }

func (stubTushareTransport) FetchMoneyflowTiers(context.Context, string, string, string) ([]MoneyflowTiers, error) {
	return nil, nil
}

func (stubTushareTransport) ProbeMoneyflow(context.Context, string, string, string) error { return nil }

// enabledTransports 与**生产可装配形态**同形：Tushare（token 有值）、东财客户端
// （恒非 nil）、Alpha Vantage（key 有值）三门启用。
//
// mootdx 故意不在位：`DATA-MOOTDX` 仍是 ⏸（没有传输实现，`Transports.Mootdx`
// 在生产装配处恒为 nil）。它的声明里 `ohlcv_minute.volume` 还是「必填无数值单位」，
// 一旦接线就会以同一条 `ErrUnitUndetermined` 拒起——补声明需要真实源的单位口径，
// 不许现在猜。该边界登记在 `docs/TASKS.md` 的 `DATA-MACRO-UNIT-ROW` ⑥。
func enabledTransports() Transports {
	return Transports{
		Tushare:         stubTushareTransport{},
		Eastmoney:       NewEastmoneyClient(),
		AlphaVantageKey: "test-key",
	}
}

// TestRegisterConnectors_EnabledPathsPassUnitGate 是 2026-12-08 事故的复现腿：
// 传输在位（`TUSHARE_TOKEN` 有值）时，注册门不许因「必填数值列未声明单位」拒收。
func TestRegisterConnectors_EnabledPathsPassUnitGate(t *testing.T) {
	reg := NewRegistry()

	err := RegisterConnectors(reg, enabledTransports())

	require.NoError(t, err, "启用态（token/key 齐备）必须过单位门：真栈 data-service 就是以此形态启动")
	for _, warning := range reg.UnitWarnings() {
		require.Contains(t, warning, "mootdx.",
			"启用态的门不许留「单位不可判」的待补列；只有关闸的 mootdx 允许出现（DATA-MOOTDX ⏸）")
	}
}

// TestTushareMacro_ValueDeclaresUnitSourceRow 钉住宏观值列的单位口径：
// 单位随行（`unit` 列），不是单值枚举能表达的静态单位。
func TestTushareMacro_ValueDeclaresUnitSourceRow(t *testing.T) {
	adapter := NewTushareMacroAdapter(stubTushareTransport{})

	schema, err := adapter.Schema(DataTypeMacro)
	require.NoError(t, err)

	var value, unit *SchemaField
	for i := range schema.Fields {
		switch schema.Fields[i].Name {
		case "value":
			value = &schema.Fields[i]
		case "unit":
			unit = &schema.Fields[i]
		}
	}
	require.NotNil(t, value, "宏观序列必须声明 value 列")
	require.NotNil(t, unit, "宏观序列必须声明 unit 列（单位随行的载体）")
	require.True(t, value.Required, "value 是必填数值列")
	require.Empty(t, value.Unit, "value 的规范单位不固定（% / 点 / 亿元 / 汇率），不许编一个静态单位")
	require.True(t, value.UnitFromRow, "value 的单位必须显式声明为「随行」")
	require.True(t, unit.Required, "单位随行时，承载单位的 unit 列必须必填——否则单位会再次变成不可判")
}

// TestUnitGate_UnitFromRowAcceptsCarriedUnit 是「单位随行」的正腿：
// 数值列声明 UnitFromRow + 必填 string 的 `unit` 载体列 ⇒ 过闸。
func TestUnitGate_UnitFromRowAcceptsCarriedUnit(t *testing.T) {
	schema := DataSchema{DataType: "macro", Fields: []SchemaField{
		{Name: "value", Type: "float", Required: true, UnitFromRow: true},
		{Name: "unit", Type: "string", Required: true},
	}}

	_, err := validateDataSchemaUnits("tushare_macro", "macro", schema, true)

	require.NoError(t, err)
}

// TestUnitGate_UnitFromRowRejectsMissingCarrier 钉住「随行」不能空口无凭：
// 没有载体列就等于单位再次不可判，必须拒收（而不是当成通过）。
func TestUnitGate_UnitFromRowRejectsMissingCarrier(t *testing.T) {
	schema := DataSchema{DataType: "macro", Fields: []SchemaField{
		{Name: "value", Type: "float", Required: true, UnitFromRow: true},
	}}

	_, err := validateDataSchemaUnits("tushare_macro", "macro", schema, true)

	require.ErrorIs(t, err, ErrUnitInvalid)
	require.Contains(t, err.Error(), "carry the per-row unit")
}

// TestUnitGate_UnitFromRowRejectsOptionalOrNonStringCarrier 钉住载体列的两种坏形状：
// 可空（单位会缺席）与类型不对（单位说不清）。
func TestUnitGate_UnitFromRowRejectsOptionalOrNonStringCarrier(t *testing.T) {
	cases := map[string]SchemaField{
		"单位列可空":   {Name: "unit", Type: "string", Required: false},
		"单位列非字符串": {Name: "unit", Type: "float", Required: true},
	}

	for name, carrier := range cases {
		t.Run(name, func(t *testing.T) {
			schema := DataSchema{DataType: "macro", Fields: []SchemaField{
				{Name: "value", Type: "float", Required: true, UnitFromRow: true},
				carrier,
			}}

			_, err := validateDataSchemaUnits("tushare_macro", "macro", schema, true)

			require.ErrorIs(t, err, ErrUnitInvalid)
		})
	}
}

// TestUnitGate_UnitFromRowRejectsStaticUnitToo 钉住「随行」与「固定」互斥：
// 两个都写不是更保险，而是自相矛盾。
func TestUnitGate_UnitFromRowRejectsStaticUnitToo(t *testing.T) {
	schema := DataSchema{DataType: "macro", Fields: []SchemaField{
		{Name: "value", Type: "float", Required: true, UnitFromRow: true, Unit: "percent"},
		{Name: "unit", Type: "string", Required: true},
	}}

	_, err := validateDataSchemaUnits("tushare_macro", "macro", schema, true)

	require.ErrorIs(t, err, ErrUnitInvalid)
	require.Contains(t, err.Error(), "together with Unit/SourceUnit/Scale")
}
