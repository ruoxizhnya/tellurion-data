package ingest

// 单位门（DATA-SCHEMA-UNIT-GATE）的三态判据：
//   - 合法（单位与规范口径一致）⇒ 过；
//   - 写错（枚举外 / 与规范不符 / 换算系数矛盾）⇒ 注册期拒；
//   - 不可判（必填数值列没声明单位）⇒ 能出网的源**拒收**；已关闸的源只**标记待补**。

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ruoxizhnya/tellurion-contracts/domain/market"
)

// unitAdapter 是只带一份 schema 的最小 connector（可控制启停）。
type unitAdapter struct {
	name    string
	enabled bool
	fields  []SchemaField
}

func (a *unitAdapter) Name() string  { return a.name }
func (a *unitAdapter) Enabled() bool { return a.enabled }
func (a *unitAdapter) SupportedTypes() []string {
	return []string{"unit_probe_daily"}
}

func (a *unitAdapter) Declarations() []ConnectorDeclaration {
	return []ConnectorDeclaration{{
		DataType:      "unit_probe_daily",
		TimeSemantics: market.VisibleAfterClose,
		VisibleField:  VisibleFieldTradeTime,
		Frequency:     market.FreqSpecDaily,
	}}
}

func (a *unitAdapter) Schema(dataType string) (DataSchema, error) {
	return DataSchema{DataType: dataType, Fields: a.fields}, nil
}

// 合法声明：注册通过，没有 unit 警告。
func TestUnitGate_AcceptsCanonicalUnits(t *testing.T) {
	reg := NewRegistry()
	require.NoError(t, reg.Register(&unitAdapter{
		name:    "unit_ok",
		enabled: true,
		fields: []SchemaField{
			{Name: "close", Type: "float", Required: true, Unit: "yuan"},
			{Name: "volume", Type: "float", Required: true, Unit: "share", SourceUnit: "lot", Scale: 100},
			{Name: "change_pct", Type: "float", Required: false, Unit: "percent"},
			{Name: "rank", Type: "int", Required: true, Unit: "count"},
		},
	}))
	assert.Empty(t, reg.UnitWarnings())
}

// 第三态 A：能出网的源，必填数值列没声明单位 ⇒ 拒收（不许默认成股/元）。
func TestUnitGate_RejectsUndeterminedUnitWhenEnabled(t *testing.T) {
	err := NewRegistry().Register(&unitAdapter{
		name:    "unit_undetermined",
		enabled: true,
		fields:  []SchemaField{{Name: "volume", Type: "float", Required: true}},
	})
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrUnitUndetermined)
	assert.Contains(t, err.Error(), "refusing to default to share/yuan")
}

// 第三态 B：已关闸的源（无真实传输、单位无法实测）只标记待补，不拦截挂载。
func TestUnitGate_MarksUndeterminedForDisabledConnector(t *testing.T) {
	reg := NewRegistry()
	require.NoError(t, reg.Register(&unitAdapter{
		name:    "unit_disabled",
		enabled: false,
		fields:  []SchemaField{{Name: "volume", Type: "int", Required: true}},
	}))

	warnings := reg.UnitWarnings()
	require.Len(t, warnings, 1)
	assert.Contains(t, warnings[0], "unit undetermined")
	assert.Contains(t, warnings[0], "before enabling")
}

// 写错 A：单位不在枚举内。
func TestUnitGate_RejectsUnknownUnitValue(t *testing.T) {
	err := NewRegistry().Register(&unitAdapter{
		name:    "unit_unknown_value",
		enabled: true,
		fields:  []SchemaField{{Name: "volume", Type: "float", Required: true, Unit: "lot"}},
	})
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrUnitInvalid)
}

// 写错 B：volume 声明成元（规范口径是股）。
func TestUnitGate_RejectsVolumeInYuan(t *testing.T) {
	err := NewRegistry().Register(&unitAdapter{
		name:    "unit_volume_yuan",
		enabled: true,
		fields:  []SchemaField{{Name: "volume", Type: "float", Required: true, Unit: "yuan"}},
	})
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrUnitMismatch)
	assert.Contains(t, err.Error(), "canonical is share")
}

// 写错 C：声明「手 → 股」却配 Scale=1（等于没换算）。
func TestUnitGate_RejectsScaleThatDoesNotConvert(t *testing.T) {
	err := NewRegistry().Register(&unitAdapter{
		name:    "unit_bad_scale",
		enabled: true,
		fields:  []SchemaField{{Name: "volume", Type: "float", Required: true, Unit: "share", SourceUnit: "lot", Scale: 1}},
	})
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrUnitScaleInvalid)

	// 反过来：单位没变却给了 >1 的系数，同样是自相矛盾。
	err = NewRegistry().Register(&unitAdapter{
		name:    "unit_same_unit_scaled",
		enabled: true,
		fields:  []SchemaField{{Name: "close", Type: "float", Required: true, Unit: "yuan", SourceUnit: "yuan", Scale: 100}},
	})
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrUnitScaleInvalid)
}

// 换算读声明：Convert 只认 Scale，没有隐藏常数。
func TestSchemaField_ConvertFollowsDeclaredScale(t *testing.T) {
	assert.Equal(t, 250.0, (SchemaField{Scale: 250}).Convert(1), "声明多少就乘多少")
	assert.Equal(t, 7.0, (SchemaField{}).Convert(7), "没有换算点时原样返回")
	assert.Equal(t, 7.0, (SchemaField{Scale: 0}).Convert(7))
	assert.Equal(t, 3.0, (SchemaField{Scale: -1}).Convert(3), "负系数视为没有换算点")
}

// 注册门不该把「Schema 解析失败」当成单位错误（历史上注册面允许只声明类型）。
func TestUnitGate_SkipsConnectorWithoutSchema(t *testing.T) {
	require.NoError(t, NewRegistry().Register(&schemaErrorConnector{}))
}

type schemaErrorConnector struct{}

func (c *schemaErrorConnector) Name() string             { return "unit_no_schema" }
func (c *schemaErrorConnector) SupportedTypes() []string { return []string{"unit_probe_daily"} }
func (c *schemaErrorConnector) Declarations() []ConnectorDeclaration {
	return []ConnectorDeclaration{{
		DataType:      "unit_probe_daily",
		TimeSemantics: market.VisibleAfterClose,
		VisibleField:  VisibleFieldTradeTime,
		Frequency:     market.FreqSpecDaily,
	}}
}
func (c *schemaErrorConnector) Schema(string) (DataSchema, error) {
	return DataSchema{}, ErrUnsupported
}
