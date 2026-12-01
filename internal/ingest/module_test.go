package ingest

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// isolateModules 把全局模块表在单个用例内清空并在结束后还原。
//
// 模块表是进程级注册面（`init` 期注册、开机期读取），用例之间必须互不可见；
// 不清空的话「默认顺序」「重名拒收」这类断言会被别的用例注册的模块污染。
func isolateModules(t *testing.T) {
	t.Helper()
	moduleMu.Lock()
	saved := registeredModules
	registeredModules = map[string]SourceModule{}
	moduleMu.Unlock()
	t.Cleanup(func() {
		moduleMu.Lock()
		registeredModules = saved
		moduleMu.Unlock()
	})
}

// stubModule 是一个「新数据源」的最小模块：只给工厂与固定 adapter。
func stubModule(name string, a DataSourceAdapter) SourceModule {
	return SourceModule{Name: name, Factory: func(MountContext) (DataSourceAdapter, error) { return a, nil }}
}

func TestRegisterModule_RejectsInvalid(t *testing.T) {
	isolateModules(t)

	require.ErrorIs(t, RegisterModule(SourceModule{}), ErrModuleInvalid, "空名字必须拒收")
	require.ErrorIs(t, RegisterModule(SourceModule{Name: "no_factory"}), ErrModuleInvalid, "nil 工厂必须拒收")
	require.ErrorIs(t,
		RegisterModule(SourceModule{Name: "   ", Factory: func(MountContext) (DataSourceAdapter, error) { return nil, nil }}),
		ErrModuleInvalid, "纯空白名字必须拒收")
}

func TestRegisterModule_RejectsDuplicate(t *testing.T) {
	isolateModules(t)

	a := newFakeAdapter("dup", DataTypeOHLCDaily, validDecl(DataTypeOHLCDaily))
	require.NoError(t, RegisterModule(stubModule("dup", a)))
	err := RegisterModule(stubModule("dup", a))
	require.ErrorIs(t, err, ErrModuleAlreadyRegistered, "同名模块不许后者覆盖前者")
}

func TestRegisteredModules_ReturnsSortedSnapshot(t *testing.T) {
	isolateModules(t)

	for _, name := range []string{"zz_feed", "aa_feed"} {
		require.NoError(t, RegisterModule(stubModule(name,
			newFakeAdapter(name, DataTypeOHLCDaily, validDecl(DataTypeOHLCDaily)))))
	}

	mods := RegisteredModules()
	require.Len(t, mods, 2)
	assert.Equal(t, "aa_feed", mods[0].Name, "快照必须按名字排序，装配顺序才可复现")
	assert.Equal(t, "zz_feed", mods[1].Name)
}

// 空配置 = 历史默认：全部内置 connector 登记，外部模块排在它们之后。
//
// 数是算出来的，不是凑出来的：12 个既有源（tushare/tushare_macro/tushare_moneyflow/
// tushare_daily_basic/mootdx/eastmoney/eastmoney_sectors/eastmoney_toplist/juchao/
// xueqiu/alpha_vantage/yahoo_finance）+ 1 个治理事件源 governance（D-19）
// + 4 个新资产声明面 options/convertible/futures/overseas（D-16）= 17 个内置。
func TestMount_DefaultOrderKeepsBuiltinsFirst(t *testing.T) {
	isolateModules(t)

	a := newFakeAdapter("second_source", DataTypeOHLCDaily, validDecl(DataTypeOHLCDaily))
	require.NoError(t, RegisterModule(stubModule("second_source", a)))

	reg, err := Mount(Transports{}, MountConfig{})
	require.NoError(t, err)
	assert.Len(t, reg.Names(), 18, "17 个内置 + 1 个外部模块")
	assert.Equal(t, []string{"tushare", "mootdx", "second_source"}, reg.Chains()[DataTypeOHLCDaily],
		"未配置优先级的模块排在注册顺序之后")
}

// 配置优先级 = 兜底链顺序：第二数据源被放到链首后，取数真的落到它身上。
func TestMount_ConfigOrderDrivesChainAndFetch(t *testing.T) {
	isolateModules(t)

	second := newFakeAdapter("second_source", DataTypeOHLCDaily, validDecl(DataTypeOHLCDaily),
		DataItem{Symbol: "600519.SH", TradeTime: time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC),
			Data: map[string]interface{}{"close": 1700.0}})
	require.NoError(t, RegisterModule(stubModule("second_source", second)))

	reg, err := Mount(Transports{}, MountConfig{Order: []string{"second_source"}})
	require.NoError(t, err)
	assert.Equal(t, []string{"second_source", "tushare", "mootdx"}, reg.Chains()[DataTypeOHLCDaily],
		"配置里列出的源必须在链首")

	resp, err := reg.Fetch(context.Background(), FetchRequest{DataType: DataTypeOHLCDaily})
	require.NoError(t, err, "第二数据源启用且链首有它 ⇒ 取数不许失败")
	assert.Equal(t, "second_source", resp.Source)
	require.Len(t, resp.Items, 1)
	assert.Equal(t, 1, second.calls)
}

// 配置非空时，未列出的模块只是「登记但关闸」：声明仍在，取数不再碰它。
//
// 这里必须用**构造即启用**的假源来验，而不是拿恒 disabled 的内置门凑数：
// 后者（如无客户端的东财）本来就关着，断言 false 什么也证明不了。
func TestMount_OrderDisablesUnlistedModules(t *testing.T) {
	isolateModules(t)

	listed := newFakeAdapter("listed_feed", DataTypeOHLCDaily, validDecl(DataTypeOHLCDaily),
		DataItem{Symbol: "600519.SH", TradeTime: time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC),
			Data: map[string]interface{}{"close": 1.0}})
	unlisted := newFakeAdapter("unlisted_feed", DataTypeOHLCDaily, validDecl(DataTypeOHLCDaily),
		DataItem{Symbol: "600519.SH", TradeTime: time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC),
			Data: map[string]interface{}{"close": 2.0}})
	require.NoError(t, RegisterModule(stubModule("listed_feed", listed)))
	require.NoError(t, RegisterModule(stubModule("unlisted_feed", unlisted)))

	reg, err := Mount(Transports{}, MountConfig{Order: []string{"listed_feed"}})
	require.NoError(t, err)

	assert.True(t, enabledOf(t, reg, "listed_feed"), "列出的源保持自己的启停判定")
	assert.False(t, enabledOf(t, reg, "unlisted_feed"), "未列进 DATA_SOURCES 的源必须被关闸（紧选择）")
	assert.False(t, enabledOf(t, reg, "eastmoney"), "内置门同样适用紧选择")

	resp, err := reg.Fetch(context.Background(), FetchRequest{DataType: DataTypeOHLCDaily})
	require.NoError(t, err)
	assert.Equal(t, "listed_feed", resp.Source)
	assert.Equal(t, 0, unlisted.calls, "被关闸的源一次都不许被碰到")

	_, fetchErr := reg.Fetch(context.Background(), FetchRequest{DataType: DataTypeTopList})
	require.Error(t, fetchErr, "只由未列出源服务的 data_type 必须响亮失败")
	assert.Contains(t, fetchErr.Error(), "disabled")
}

func enabledOf(t *testing.T, reg *Registry, name string) bool {
	t.Helper()
	c, err := reg.Get(name)
	require.NoError(t, err)
	adapter, ok := c.(DataSourceAdapter)
	require.True(t, ok)
	return adapter.Enabled()
}

func TestMount_RejectsUnknownModuleNames(t *testing.T) {
	isolateModules(t)

	_, err := Mount(Transports{}, MountConfig{Order: []string{"nope"}})
	require.ErrorIs(t, err, ErrModuleNotRegistered, "计划里点了没注册的模块 ⇒ 装配期失败，不许静默少一个门")

	_, err = Mount(Transports{}, MountConfig{Settings: map[string]MountSettings{"nope": {"enabled": "true"}}})
	require.ErrorIs(t, err, ErrModuleNotRegistered, "给没注册的模块配了参数同样是配置错")
}

func TestMount_RejectsDuplicateOrderEntries(t *testing.T) {
	isolateModules(t)

	_, err := Mount(Transports{}, MountConfig{Order: []string{"tushare", "tushare"}})
	require.ErrorIs(t, err, ErrModuleInvalid)
}

func TestMount_RejectsBrokenFactories(t *testing.T) {
	isolateModules(t)

	boom := errors.New("boom")
	require.NoError(t, RegisterModule(SourceModule{Name: "broken", Factory: func(MountContext) (DataSourceAdapter, error) {
		return nil, boom
	}}))
	_, err := Mount(Transports{}, MountConfig{})
	require.ErrorIs(t, err, ErrModuleInvalid, "工厂失败要带上下文，不能把启动失败伪装成取数失败")
	require.Contains(t, err.Error(), "broken")

	isolateModules(t)
	require.NoError(t, RegisterModule(SourceModule{Name: "nil_adapter", Factory: func(MountContext) (DataSourceAdapter, error) {
		return nil, nil
	}}))
	_, err = Mount(Transports{}, MountConfig{})
	require.ErrorIs(t, err, ErrModuleInvalid, "工厂返回 nil adapter 是契约违规")

	isolateModules(t)
	mismatched := newFakeAdapter("someone_else", DataTypeOHLCDaily, validDecl(DataTypeOHLCDaily))
	require.NoError(t, RegisterModule(stubModule("declared_name", mismatched)))
	_, err = Mount(Transports{}, MountConfig{})
	require.ErrorIs(t, err, ErrModuleInvalid, "模块名与 adapter.Name() 不一致会让日志与链指向两个名字")
	require.Contains(t, err.Error(), "declared_name")
}

func TestMount_RejectsModuleShadowingBuiltin(t *testing.T) {
	isolateModules(t)

	require.NoError(t, RegisterModule(stubModule("tushare",
		newFakeAdapter("tushare", DataTypeOHLCDaily, validDecl(DataTypeOHLCDaily)))))
	_, err := Mount(Transports{}, MountConfig{})
	require.ErrorIs(t, err, ErrModuleAlreadyRegistered, "外部模块不许顶替内置 connector 的名字")
}

// 本单的验收钉子：一个**只存在于测试文件里**的新源，`RegisterModule` 之后就
// 能靠配置挂载、走完整 ETL 链落库——`internal/ingest` 的装配、链、闸门、
// 去重、写面一行都没改。
func TestMount_NewSourceConnectsWithoutCoreChanges(t *testing.T) {
	isolateModules(t)

	fresh := newFakeAdapter("second_source", DataTypeOHLCDaily, validDecl(DataTypeOHLCDaily),
		DataItem{Symbol: "600519.SH", TradeTime: time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC),
			Data: map[string]interface{}{"close": 1700.0}},
		DataItem{Symbol: "000001.SZ", TradeTime: time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC),
			Data: map[string]interface{}{"close": 11.5}},
	)

	var sawSettings MountSettings
	require.NoError(t, RegisterModule(SourceModule{Name: "second_source",
		Factory: func(c MountContext) (DataSourceAdapter, error) {
			sawSettings = c.Settings
			return fresh, nil
		}}))

	cfg, err := ParseMountConfig([]string{
		"DATA_SOURCES=second_source",
		"DATA_SOURCE_SECOND_SOURCE_ENABLED=true",
		"DATA_SOURCE_SECOND_SOURCE_ENDPOINT=http://127.0.0.1:1/bars",
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"second_source"}, cfg.Order)

	reg, err := Mount(Transports{}, cfg)
	require.NoError(t, err)
	require.True(t, sawSettings.Bool("enabled"), "配置必须按模块名原样送达工厂")
	assert.Equal(t, "http://127.0.0.1:1/bars", sawSettings.Value("endpoint"))

	decl, err := reg.DeclarationFor(DataTypeOHLCDaily)
	require.NoError(t, err)
	require.NotEmpty(t, decl.VisibleField)

	store := &fakeStore{}
	clock := func() time.Time { return time.Date(2026, 1, 16, 12, 0, 0, 0, time.UTC) }
	result, err := NewETLPipeline(reg, store).WithClock(clock).Process(context.Background(),
		FetchRequest{DataType: DataTypeOHLCDaily}, passthroughNormalizer)
	require.NoError(t, err)

	assert.Equal(t, "second_source", result.Source)
	assert.Equal(t, 2, result.Persisted)
	require.Len(t, store.points, 2)
	for _, p := range store.points {
		assert.Equal(t, "second_source", p.Source, "落库来源必须是新源自己的名字")
		require.NotNil(t, p.VisibleAt, "新源的点同样要过闸门（nil = 闸门没跑）")
		assert.False(t, p.VisibleAt.IsZero(), "新源的点同样要过闸门")
	}
}

func TestParseMountConfig_ReadsSourcesAndSettings(t *testing.T) {
	isolateModules(t)
	require.NoError(t, RegisterModule(stubModule("second_source",
		newFakeAdapter("second_source", DataTypeOHLCDaily, validDecl(DataTypeOHLCDaily)))))

	cfg, err := ParseMountConfig([]string{
		"DATA_SOURCES= second_source , tushare ",
		"DATA_SOURCE_SECOND_SOURCE_ENDPOINT=http://127.0.0.1:9/quote",
		"DATA_SOURCE_SECOND_SOURCE_ENABLED=true",
		"PATH=/usr/bin:/bin",
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"second_source", "tushare"}, cfg.Order, "顺序保留、空白裁掉")
	assert.Equal(t, MountSettings{
		"endpoint": "http://127.0.0.1:9/quote",
		"enabled":  "true",
	}, cfg.Settings["second_source"])
}

func TestParseMountConfig_EmptySources(t *testing.T) {
	isolateModules(t)

	cfg, err := ParseMountConfig([]string{"DATA_SOURCES=,, "})
	require.NoError(t, err)
	assert.Empty(t, cfg.Order, "空清单 = 不覆盖默认装配")
}

func TestParseMountConfig_RejectsUnknownModuleSettings(t *testing.T) {
	isolateModules(t)

	_, err := ParseMountConfig([]string{"DATA_SOURCE_NOPE_ENABLED=true"})
	require.ErrorIs(t, err, ErrModuleNotRegistered, "拼错的模块名要在启动期炸，不要静默忽略配置")

	_, err = ParseMountConfig([]string{"DATA_SOURCES=tushare,tushare"})
	require.ErrorIs(t, err, ErrModuleInvalid)
}

func TestMountSettings_ValueAndBool(t *testing.T) {
	settings := MountSettings{"endpoint": "  http://x  ", "enabled": "TRUE", "bad": "not-a-bool"}
	assert.Equal(t, "http://x", settings.Value("endpoint"))
	assert.Equal(t, "", settings.Value("missing"))
	assert.True(t, settings.Bool("enabled"))
	assert.False(t, settings.Bool("missing"))
	assert.False(t, settings.Bool("bad"))

	var nilSettings MountSettings
	assert.Equal(t, "", nilSettings.Value("any"))
	assert.False(t, nilSettings.Bool("any"))
}
