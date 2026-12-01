package altfeed

// 模块级验收（不碰库）：证明「形状不同的源」在**只给配置**的前提下就能装进
// 挂载面并按规范层交出数据。真库那条链路在 `pipeline_pg_test.go`。

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ruoxizhnya/tellurion-contracts/domain/market"

	"tellurion-data/internal/ingest"
)

// mounted 用给定的环境变量装出注册表，返回 altfeed 的运行时对象。
func mounted(t *testing.T, environ ...string) ingest.DataSourceAdapter {
	t.Helper()
	require.NoError(t, Register(), "登记失败时后面所有断言都没有意义")

	cfg, err := ingest.ParseMountConfig(environ)
	require.NoError(t, err)

	reg, err := ingest.Mount(ingest.Transports{}, cfg)
	require.NoError(t, err)

	got, err := reg.Get(ModuleName)
	require.NoError(t, err)
	adapter, ok := got.(ingest.DataSourceAdapter)
	require.True(t, ok)
	return adapter
}

// 默认关闸：登记 ≠ 启用。没显式开闸时它就是不出网。
func TestAltfeed_DefaultDisabled(t *testing.T) {
	a := mounted(t, "DATA_SOURCES=altfeed")
	assert.False(t, a.Enabled(), "没配 DATA_SOURCE_ALTFEED_ENABLED 时不许出网")

	_, err := a.Fetch(context.Background(), ingest.FetchRequest{
		DataType:  ingest.DataTypeOHLCDaily,
		Symbols:   []string{SymbolFull},
		StartDate: day(0),
		EndDate:   day(1),
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "DATA_SOURCE_ALTFEED_ENABLED")
}

// 只给配置就能挂上，并且交出来的是**规范层**形状（股 / 元），不是源侧形状。
func TestAltfeed_ConfigOnlyMountYieldsCanonicalBars(t *testing.T) {
	a := mounted(t,
		"DATA_SOURCES=altfeed",
		"DATA_SOURCE_ALTFEED_ENABLED=true",
	)
	require.True(t, a.Enabled())

	resp, err := a.Fetch(context.Background(), ingest.FetchRequest{
		DataType:  ingest.DataTypeOHLCDaily,
		Symbols:   []string{SymbolFull},
		StartDate: day(0),
		EndDate:   day(2),
	})
	require.NoError(t, err)
	require.Len(t, resp.Items, 3)
	assert.Equal(t, ModuleName, resp.Source)

	for i, item := range resp.Items {
		assert.Equal(t, SymbolFull, item.Symbol)
		assert.Equal(t, day(i), item.TradeTime, "源侧 YYYYMMDD 必须被解析成日期")
		assert.Equal(t, 50+float64(i), item.Data["close"], "价位单位不变（元）")
		assert.Equal(t, float64(1000+i)*100, item.Data["volume"], "成交量必须由「手」换算成「股」")
		assert.Equal(t, float64(i+1)*7000, item.Data["turnover"], "成交额必须由「千元」换算成「元」")
	}
}

// 缺失模式：源侧 `amt_k` 空串 = **未披露**，落成「没有 turnover 这个键」，
// 而不是成交额 0。这条是「缺失 ≠ 0」在源适配层的样子。
func TestAltfeed_UndisclosedTurnoverIsAbsentNotZero(t *testing.T) {
	a := mounted(t,
		"DATA_SOURCES=altfeed",
		"DATA_SOURCE_ALTFEED_ENABLED=true",
	)

	resp, err := a.Fetch(context.Background(), ingest.FetchRequest{
		DataType:  ingest.DataTypeOHLCDaily,
		Symbols:   []string{SymbolPartial},
		StartDate: day(0),
		EndDate:   day(2),
	})
	require.NoError(t, err)
	require.Len(t, resp.Items, 3)

	_, hasTurnover := resp.Items[0].Data["turnover"]
	assert.False(t, hasTurnover, "未披露的成交额不许折成 0")

	assert.Equal(t, float64(2)*7000, resp.Items[1].Data["turnover"], "披露了的照常换算")
	_, hasTurnover = resp.Items[2].Data["turnover"]
	assert.False(t, hasTurnover)
}

// 声明面：规范层字段 + 单位，且与既有日线源同语义（同一 data_type 两条声明
// 对不上会被 `DeclarationFor` 当场拒收，那是设计正确的一面）。
func TestAltfeed_DeclaresCanonicalSchemaAndSharedSemantics(t *testing.T) {
	a := mounted(t,
		"DATA_SOURCES=altfeed",
		"DATA_SOURCE_ALTFEED_ENABLED=true",
	)

	schema, err := a.Schema(ingest.DataTypeOHLCDaily)
	require.NoError(t, err)

	units := map[string]string{}
	for _, f := range schema.Fields {
		units[f.Name] = f.Unit
	}
	assert.Equal(t, "yuan", units["open"])
	assert.Equal(t, "yuan", units["close"])
	assert.Equal(t, "share", units["volume"], "规范层成交量口径是股")
	assert.Equal(t, "yuan", units["turnover"])

	reg, err := ingest.Mount(ingest.Transports{}, ingest.MountConfig{
		Order:    []string{"altfeed"},
		Settings: map[string]ingest.MountSettings{"altfeed": {EnabledSetting: "true"}},
	})
	require.NoError(t, err)
	decl, err := reg.DeclarationFor(ingest.DataTypeOHLCDaily)
	require.NoError(t, err, "与既有日线源声明冲突时这里会红")
	assert.Equal(t, market.VisibleAfterClose, decl.TimeSemantics)
	assert.Equal(t, ingest.VisibleFieldTradeTime, decl.VisibleField)
}

// 失败语义：不支持的类型 / 没给票池都响亮失败，不许「返回空结果当成功」。
func TestAltfeed_FetchFailsLoudOnBadRequests(t *testing.T) {
	a := mounted(t,
		"DATA_SOURCES=altfeed",
		"DATA_SOURCE_ALTFEED_ENABLED=true",
	)

	_, err := a.Fetch(context.Background(), ingest.FetchRequest{
		DataType:  "altfeed_nope",
		Symbols:   []string{SymbolFull},
		StartDate: day(0),
		EndDate:   day(1),
	})
	assert.ErrorIs(t, err, ingest.ErrUnsupported)

	_, err = a.Fetch(context.Background(), ingest.FetchRequest{
		DataType:  ingest.DataTypeOHLCDaily,
		StartDate: day(0),
		EndDate:   day(1),
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "symbols required")
}

// parseRaw 是唯一的换算点：坏日期 / 空数值都是错误（不折 0、不猜）。
func TestParseRaw_RejectsMalformedRows(t *testing.T) {
	good := rawBar{D: "20260302", PO: "1.00", PH: "2.00", PL: "0.50", PC: "1.50", VolLot: "10", AmtK: "3", TD: "7"}

	t.Run("happy path converts units", func(t *testing.T) {
		got, err := parseRaw(good, fieldsFor(DefaultVolumeScale))
		require.NoError(t, err)
		assert.Equal(t, float64(1000), got.data["volume"])
		assert.Equal(t, float64(3000), got.data["turnover"])
	})

	t.Run("missing amount is absent", func(t *testing.T) {
		raw := good
		raw.AmtK = "  "
		got, err := parseRaw(raw, fieldsFor(DefaultVolumeScale))
		require.NoError(t, err)
		_, ok := got.data["turnover"]
		assert.False(t, ok)
	})

	t.Run("bad date", func(t *testing.T) {
		raw := good
		raw.D = "2026-03-02"
		_, err := parseRaw(raw, fieldsFor(DefaultVolumeScale))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "YYYYMMDD")
	})

	t.Run("empty price is not zero", func(t *testing.T) {
		raw := good
		raw.PC = ""
		_, err := parseRaw(raw, fieldsFor(DefaultVolumeScale))
		require.Error(t, err)
		assert.True(t, strings.Contains(err.Error(), `"pc"`))
	})
}

// 换算读声明：声明 250 股/手 时数据必须跟着变——硬写 ×100 会红。
//
// 这条是 DATA-SCHEMA-UNIT-GATE「换算关系要能被验证，而不仅被声明」的判据：
// 换算系数只有一个来源（schemaFor 的 SourceUnit/Scale），代码侧只调 Convert。
func TestAltfeed_VolumeFollowsDeclaredScale(t *testing.T) {
	a := newScaledAdapter("altfeed_scaled", true, 250)

	field := a.fields["volume"]
	assert.Equal(t, "share", field.Unit)
	assert.Equal(t, "lot", field.SourceUnit)
	assert.Equal(t, 250.0, field.Scale, "声明里的系数必须就是代码用的那个")

	resp, err := a.Fetch(context.Background(), ingest.FetchRequest{
		DataType:  ingest.DataTypeOHLCDaily,
		Symbols:   []string{SymbolFull},
		StartDate: day(0),
		EndDate:   day(0),
	})
	require.NoError(t, err)
	require.Len(t, resp.Items, 1)
	// 源侧 1000 手 ⇒ 1000 × 250 股（不是 ×100）。
	assert.Equal(t, float64(1000)*250, resp.Items[0].Data["volume"])
}

// day 返回本夹具第 i 个交易日的日期（与 altfeed 的合成锚点一致）。
func day(i int) time.Time {
	return time.Date(2026, 3, 2, 0, 0, 0, 0, time.UTC).AddDate(0, 0, i)
}
