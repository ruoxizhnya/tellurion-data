package ingest

import (
	"sort"

	"github.com/ruoxizhnya/tellurion-contracts/dataprotocol"
)

// 本文件是 17 个**内置** connector 的装配面，取代过渡期的 `Catalog()`
// 声明清单（`docs/TASKS.md` QT-40 已登记的「catalog 是过渡期双真相」）。
//
// 为什么删得掉：每条声明现在由 connector 自己的 `Declarations()` 提供
// （`declarations_*.go`），清单不再手抄一份——手抄的那份迟早与实现漂移，
// 而漂移的方向恰恰是「注册门放行了一个实际没声明的源」。
//
// 传输由调用方注入：本仓不持有 HTTP/SDK 客户端（那是 core 的搬迁尾巴），
// 因此装配参数用 `Transports` 显式列出，nil 表示该门以 disabled 注册
// （取数时跳过，启动不失败）。
//
// 2026-12-01 起（ADR-0013）：这 17 个 connector 只是**内置模块**的一份清单，
// 与外部模块走同一个挂载面（`SourceModule` / `Mount`）。新增数据源不需要
// 改本文件——注册一个模块并在 `DATA_SOURCES` 里挂载即可；本文件只在
// 「新增内置 connector」（随二进制发布、无外部配置的一等源）时才动。

// Wire data type 取值（契约单源：`tellurion-contracts:dataprotocol`，QT-40 X1a）。
//
// 它们是**跨语言契约**：落库的 data_type、声明里的 DataType、读方的过滤值
// 必须逐字一致。取值只在契约里定义一次，这里保留本包导出名做别名，12 个
// connector 的调用点零改动；契约改值时本包取值在编译期随之改变，不再有
// 第二份副本漂移。
const (
	DataTypeOHLCDaily   = dataprotocol.DataTypeOHLCDaily
	DataTypeOHLCMinute  = dataprotocol.DataTypeOHLCMinute
	DataTypeRealtime    = dataprotocol.DataTypeRealtime
	DataTypeCapitalFlow = dataprotocol.DataTypeCapitalFlow
	DataTypeFundamental = dataprotocol.DataTypeFundamental
	DataTypeSectors     = dataprotocol.DataTypeSectors
	DataTypeStockSector = dataprotocol.DataTypeStockSector
	DataTypeTopList     = dataprotocol.DataTypeTopList
	DataTypeLimitUpPool = dataprotocol.DataTypeLimitUpPool
	DataTypeAnnounce    = dataprotocol.DataTypeAnnounce
	DataTypeNews        = dataprotocol.DataTypeNews
	DataTypeHotSearch   = dataprotocol.DataTypeHotSearch
	DataTypeGlobalOHLCV = dataprotocol.DataTypeGlobalOHLCV
	DataTypeMacro       = dataprotocol.DataTypeMacro
	DataTypeDailyBasic  = dataprotocol.DataTypeDailyBasic
)

// Transports 是 connector 依赖的传输实现集合。nil 字段 = 该门 disabled。
type Transports struct {
	Tushare TushareTransport
	Mootdx  MootdxTransport
	// Eastmoney 是东财 HTTP 客户端（三个东财门共用）。
	Eastmoney *EastmoneyClient
	// AlphaVantageKey 是 Alpha Vantage 的 API key（空 = disabled）。
	AlphaVantageKey string
}

// builtinSpec 是内置 connector 的构造说明。
//
// 它是本文件唯一的一份「内置清单」：`Connectors` / `ConnectorNames` /
// `builtinModules` 全部从它派生，避免模块表与构造表写成两份。
type builtinSpec struct {
	name string
	new  func(Transports) DataSourceAdapter
}

func builtinSpecs() []builtinSpec {
	return []builtinSpec{
		{"tushare", func(t Transports) DataSourceAdapter { return NewTushareAdapter(t.Tushare) }},
		{"tushare_macro", func(t Transports) DataSourceAdapter { return NewTushareMacroAdapter(t.Tushare) }},
		{"tushare_moneyflow", func(t Transports) DataSourceAdapter { return NewTushareMoneyflowAdapter(t.Tushare) }},
		{"tushare_daily_basic", func(t Transports) DataSourceAdapter { return NewTushareDailyBasicAdapter(t.Tushare) }},
		{"mootdx", func(t Transports) DataSourceAdapter { return NewMootdxAdapter(t.Mootdx) }},
		{"eastmoney", func(t Transports) DataSourceAdapter { return NewEastmoneyAdapter(t.Eastmoney) }},
		{"eastmoney_sectors", func(t Transports) DataSourceAdapter { return NewEastmoneySectorsAdapter(t.Eastmoney) }},
		{"eastmoney_toplist", func(t Transports) DataSourceAdapter { return NewEastmoneyTopListAdapter(t.Eastmoney) }},
		{"juchao", func(Transports) DataSourceAdapter { return NewJuchaoAdapter() }},
		{"governance", func(Transports) DataSourceAdapter { return NewGovernanceAdapter() }},
		{"xueqiu", func(Transports) DataSourceAdapter { return NewXueqiuAdapter() }},
		{"alpha_vantage", func(t Transports) DataSourceAdapter { return NewAlphaVantageAdapter(t.AlphaVantageKey) }},
		{"yahoo_finance", func(Transports) DataSourceAdapter { return NewYahooFinanceAdapter() }},
		// D-16（I-V16.P3）四类新资产的**声明用** connector：随二进制发布、
		// 不读外部配置，因此登记在内置清单。Enabled 固定 false，本轮不发
		// 真实请求（见 declarations_{options,convertible,futures,overseas}.go）。
		{"options", func(Transports) DataSourceAdapter { return NewOptionsAdapter() }},
		{"convertible", func(Transports) DataSourceAdapter { return NewConvertibleAdapter() }},
		{"futures", func(Transports) DataSourceAdapter { return NewFuturesAdapter() }},
		{"overseas", func(Transports) DataSourceAdapter { return NewOverseasAdapter() }},
	}
}

// Connectors 返回 17 个内置 connector（每次调用返回新实例，防调用方改动内部状态）。
//
// 顺序即登记顺序；`Registry.Names()` 会按名字排序，因此这里的顺序只影响日志。
func Connectors(t Transports) []DataSourceAdapter {
	specs := builtinSpecs()
	out := make([]DataSourceAdapter, 0, len(specs))
	for _, s := range specs {
		out = append(out, s.new(t))
	}
	return out
}

// ConnectorNames 返回 17 个内置 connector 的稳定名字（跨仓契约，改名会静默改变注册面）。
func ConnectorNames() []string {
	specs := builtinSpecs()
	out := make([]string, 0, len(specs))
	for _, s := range specs {
		out = append(out, s.name)
	}
	sort.Strings(out)
	return out
}

// builtinModules 把 17 个内置 connector 表达成挂载面的模块。
//
// 内置模块的工厂**不读** `MountSettings`：它们的传输由装配方经 `Transports`
// 预建（`*tushare.Client` 的 token / 复权基准账本都在装配处注入，见
// `cmd/dataservice`）。外部模块才从配置里取自己的端点与开关。
func builtinModules() []SourceModule {
	specs := builtinSpecs()
	out := make([]SourceModule, 0, len(specs))
	for _, spec := range specs {
		constructor := spec.new
		out = append(out, SourceModule{
			Name: spec.name,
			Factory: func(c MountContext) (DataSourceAdapter, error) {
				return constructor(c.Transports), nil
			},
		})
	}
	return out
}

// RegisterConnectors 把 17 个内置 connector 装进注册表（任一被拒即返回错误，
// 不跳过——漏声明的源必须让进程起不来，而不是静默少一个门）。
//
// 它是「只要声明面」的入口（`assembly.DeclarationsRegistry` 与注册门测试）；
// 生产装配走 `Mount`，同时容纳外部模块与配置化优先级。
func RegisterConnectors(reg *Registry, t Transports) error {
	for _, c := range Connectors(t) {
		if err := reg.Register(c); err != nil {
			return err
		}
	}
	return nil
}
