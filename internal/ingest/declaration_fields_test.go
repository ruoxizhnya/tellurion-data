package ingest

// D-15（`I-V16.P2`）声明扩字段的兼容守卫。
//
// 本条只允许**纯加法**：既有字段的名字/类型/单位/必填性一个都不许变，新字段
// 一律非必填（上游未回即缺失，不拿 0 顶包）。这条闸对着的是「扩字段顺手把
// 旧字段的 unit 改一改」这类静默变更——它不会让任何编译失败，却会让历史数据
// 的单位口径漂移。

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// dailyBasicLegacyFields 是 D-15 之前的 daily_basic 声明形状（逐字基线）。
// 改动这里的任何一项都等于改了既有字段语义，必须另立单据。
var dailyBasicLegacyFields = []SchemaField{
	{Name: "ts_code", Type: "string", Required: true},
	{Name: "trade_date", Type: "date", Required: true},
	{Name: "turnover_rate", Type: "float", Required: false, Unit: "percent"},
	{Name: "turnover_rate_f", Type: "float", Required: false, Unit: "percent"},
	{Name: "volume_ratio", Type: "float", Required: false},
}

func dailyBasicSchema(t *testing.T) DataSchema {
	t.Helper()
	s, err := NewTushareDailyBasicAdapter(nil).Schema(DataTypeDailyBasic)
	require.NoError(t, err)
	return s
}

func TestDeclarationFields(t *testing.T) {
	s := dailyBasicSchema(t)

	t.Run("legacy fields keep name type unit and order", func(t *testing.T) {
		require.GreaterOrEqual(t, len(s.Fields), len(dailyBasicLegacyFields),
			"扩字段只能追加，不能替换既有字段")
		require.Equal(t, dailyBasicLegacyFields, s.Fields[:len(dailyBasicLegacyFields)],
			"既有字段的名字/类型/单位/必填性必须逐字不变（扩字段是纯加法）")
	})

	t.Run("share columns are appended as optional share units", func(t *testing.T) {
		want := []string{"total_share", "float_share", "free_share"}
		byName := map[string]SchemaField{}
		for _, f := range s.Fields {
			byName[f.Name] = f
		}
		for _, name := range want {
			f, ok := byName[name]
			require.True(t, ok, "%s 必须进 daily_basic 声明（宽度补项的接口面）", name)
			require.Equal(t, "float", f.Type)
			require.Equal(t, "share", f.Unit, "%s 的单位口径固定为 share", name)
			require.False(t, f.Required, "%s 非必填：上游未回即缺失，不许变成必填", name)
		}
	})

	t.Run("all builtin connectors still pass the registration gate", func(t *testing.T) {
		// 扩字段不得让任何既有 connector 的声明与 schema 矛盾（注册门逐条校验
		// SupportedTypes / 枚举 / 可见锚点）。
		//
		// 17 是**实际登记面**：12 个既有源 + governance（D-19）+ 4 个新资产声明面
		// （D-16 的 options/convertible/futures/overseas）。这里按真实登记面断言，
		// 不为了让数字变小去压登记面。
		reg := NewRegistry()
		require.NoError(t, RegisterConnectors(reg, Transports{}))
		require.Len(t, reg.Names(), 17)
	})
}
