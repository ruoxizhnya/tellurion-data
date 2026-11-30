package mockfeed

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion-data/internal/ingest"
)

// fakeSink 是写面 port 的替身：只记录管线交给它什么。
type fakeSink struct {
	calls    int
	dataType string
	points   []ingest.UnifiedDataPoint
}

func (f *fakeSink) BulkInsert(ctx context.Context, dataType string, points []ingest.UnifiedDataPoint) (int, int, error) {
	return f.BulkInsertWithOptions(ctx, dataType, points, ingest.BulkWriteOptions{})
}

func (f *fakeSink) BulkInsertWithOptions(_ context.Context, dataType string, points []ingest.UnifiedDataPoint, _ ingest.BulkWriteOptions) (int, int, error) {
	f.calls++
	f.dataType = dataType
	f.points = append([]ingest.UnifiedDataPoint(nil), points...)
	return len(points), 0, nil
}

func passthrough(item ingest.DataItem, source, dataType string) ingest.UnifiedDataPoint {
	return ingest.NewUnifiedDataPoint(item.Symbol, source, dataType, item.TradeTime, time.Time{}, item.Data)
}

func mount(t *testing.T, environ []string) *ingest.Registry {
	t.Helper()
	require.NoError(t, Register())
	cfg, err := ingest.ParseMountConfig(environ)
	require.NoError(t, err)
	reg, err := ingest.Mount(ingest.Transports{}, cfg)
	require.NoError(t, err)
	return reg
}

func fetchDaily(t *testing.T, reg *ingest.Registry, symbols ...string) (*ingest.FetchResponse, error) {
	t.Helper()
	return reg.Fetch(context.Background(), ingest.FetchRequest{
		DataType:  ingest.DataTypeOHLCDaily,
		Symbols:   symbols,
		StartDate: time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC),
		EndDate:   time.Date(2026, 1, 7, 0, 0, 0, 0, time.UTC),
	})
}

// 默认关闸：登记 ≠ 启用。没配开关时它只是声明面的一部分，取数一律响亮失败。
func TestMockfeed_IsRegisteredButDisabledByDefault(t *testing.T) {
	reg := mount(t, nil)

	got, err := reg.Get(ModuleName)
	require.NoError(t, err, "登记不等于启用：模块必须已经挂在注册面里")
	adapter, ok := got.(ingest.DataSourceAdapter)
	require.True(t, ok)
	assert.False(t, adapter.Enabled(), "夹具默认必须是关闸的")
	require.Error(t, adapter.HealthCheck(context.Background()))

	_, err = fetchDaily(t, reg, "600519.SH")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "disabled")
}

// 验收主腿：只靠配置挂载，就能取到确定性日线并落库。
func TestMockfeed_EnabledByConfigServesDailyBars(t *testing.T) {
	reg := mount(t, []string{
		"DATA_SOURCES=mockfeed",
		"DATA_SOURCE_MOCKFEED_ENABLED=true",
	})

	resp, err := fetchDaily(t, reg, "600519.SH")
	require.NoError(t, err)
	assert.Equal(t, ModuleName, resp.Source)
	require.Len(t, resp.Items, 3, "2026-01-05..07 三天")
	assert.Equal(t, "600519.SH", resp.Items[0].Symbol)
	assert.Equal(t, time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC), resp.Items[0].TradeTime)
	assert.InDelta(t, 100.0, resp.Items[0].Data["close"], 1e-9)
	assert.InDelta(t, 102.0, resp.Items[2].Data["close"], 1e-9)
}

// 同一条链：新源的点必须过声明门、闸门与去重，再交给写面——不是绕过去写库。
func TestMockfeed_PointsFlowThroughTheSharedPipeline(t *testing.T) {
	reg := mount(t, []string{
		"DATA_SOURCES=mockfeed",
		"DATA_SOURCE_MOCKFEED_ENABLED=true",
	})

	sink := &fakeSink{}
	clock := func() time.Time { return time.Date(2026, 1, 8, 12, 0, 0, 0, time.UTC) }
	result, err := ingest.NewETLPipeline(reg, sink).WithClock(clock).Process(context.Background(),
		ingest.FetchRequest{
			DataType:  ingest.DataTypeOHLCDaily,
			Symbols:   []string{"600519.SH", "000001.SZ"},
			StartDate: time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC),
			EndDate:   time.Date(2026, 1, 6, 0, 0, 0, 0, time.UTC),
		}, passthrough)
	require.NoError(t, err)

	assert.Equal(t, ModuleName, result.Source)
	assert.Equal(t, 4, result.Fetched)
	assert.Equal(t, 4, result.Persisted)
	require.Equal(t, 1, sink.calls)
	assert.Equal(t, ingest.DataTypeOHLCDaily, sink.dataType)
	require.Len(t, sink.points, 4)
	for _, p := range sink.points {
		assert.Equal(t, ModuleName, p.Source, "落库来源必须是新源自己的名字")
		assert.False(t, p.VisibleAt.IsZero(), "闸门必须给每个点落可见时刻")
		assert.Equal(t, clock(), p.IngestTime)
	}
}

// 声明面与内置日线源（tushare）同形：两条源服务同一 data_type 时不许自相矛盾。
func TestMockfeed_DeclarationMatchesBuiltinDailySemantics(t *testing.T) {
	reg := mount(t, nil)

	decl, err := reg.DeclarationFor(ingest.DataTypeOHLCDaily)
	require.NoError(t, err)
	assert.Equal(t, ingest.VisibleFieldTradeTime, decl.VisibleField)
	assert.Equal(t, ingest.DataTypeOHLCDaily, decl.DataType)
}

// 边界内的失败语义：不支持的类型 / 缺符号都要在夹具自己身上说清楚。
func TestMockfeed_FetchRejectsUnsupportedAndUnscopedRequests(t *testing.T) {
	require.NoError(t, Register())
	cfg, err := ingest.ParseMountConfig([]string{"DATA_SOURCE_MOCKFEED_ENABLED=true"})
	require.NoError(t, err)
	reg, err := ingest.Mount(ingest.Transports{}, cfg)
	require.NoError(t, err)
	got, err := reg.Get(ModuleName)
	require.NoError(t, err)
	adapter := got.(ingest.DataSourceAdapter)

	_, err = adapter.Fetch(context.Background(), ingest.FetchRequest{
		DataType:  ingest.DataTypeCapitalFlow,
		StartDate: time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC),
		EndDate:   time.Date(2026, 1, 6, 0, 0, 0, 0, time.UTC),
	})
	require.True(t, errors.Is(err, ingest.ErrUnsupported), "不支持的类型必须报 ErrUnsupported，别返回空结果")

	_, err = adapter.Fetch(context.Background(), ingest.FetchRequest{
		DataType:  ingest.DataTypeOHLCDaily,
		StartDate: time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC),
		EndDate:   time.Date(2026, 1, 6, 0, 0, 0, 0, time.UTC),
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "symbols required", "缺符号不许退化成全市场取数")
}

// 适配器面剩余方法：类型、限流、schema 分诊与启用态健康检查。
func TestMockfeed_AdapterSurface(t *testing.T) {
	require.NoError(t, Register())
	cfg, err := ingest.ParseMountConfig([]string{"DATA_SOURCE_MOCKFEED_ENABLED=true"})
	require.NoError(t, err)
	reg, err := ingest.Mount(ingest.Transports{}, cfg)
	require.NoError(t, err)
	got, err := reg.Get(ModuleName)
	require.NoError(t, err)
	adapter := got.(ingest.DataSourceAdapter)

	assert.Equal(t, ingest.AdapterTypeHTTP, adapter.Type())
	assert.Equal(t, ingest.RateLimitConfig{}, adapter.RateLimit())
	assert.NoError(t, adapter.HealthCheck(context.Background()), "启用态健康检查必须可通过")

	schema, err := adapter.Schema(ingest.DataTypeOHLCDaily)
	require.NoError(t, err)
	assert.Equal(t, ingest.DataTypeOHLCDaily, schema.DataType)
	assert.NotEmpty(t, schema.Fields)

	_, err = adapter.Schema(ingest.DataTypeMacro)
	require.True(t, errors.Is(err, ingest.ErrUnsupported))
}

func TestClampDays_CapsAndRejectsInvertedWindows(t *testing.T) {
	start := time.Date(2026, 1, 5, 15, 30, 0, 0, time.UTC)
	end := time.Date(2026, 1, 31, 0, 0, 0, 0, time.UTC)

	days := clampDays(start, end)
	require.Len(t, days, maxDaysPerFetch, "夹具不做无界批量")
	assert.Equal(t, time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC), days[0])

	assert.Empty(t, clampDays(end, start), "倒置区间返回空而不是编造日期")
	assert.Empty(t, clampDays(time.Time{}, end))
}
