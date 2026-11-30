// Package mockfeed 是「第二数据源」接入边界的验收夹具（ADR-0013）。
//
// 它存在的唯一目的是证明「接入一个新数据源不需要改核心代码」：本包只
// import `internal/ingest`，自己实现注册面 4 方法（`Connector`）与运行时面
// 9 方法（`DataSourceAdapter`），经 `ingest.RegisterModule` 挂进注册表；
// 装配处只调一次 `sources.Register()`，再用 `DATA_SOURCES=mockfeed` 挂载。
// `internal/ingest` 的兜底链、闸门、ETL、去重与写面一行未改。
//
// 默认**关闸**：只有显式 `DATA_SOURCE_MOCKFEED_ENABLED=true` 才启用。它产出
// 的是合成的确定性日线（`close = 100 + 序号`），落库来源标记为 `mockfeed`
// ——只用于验收 / 联调，不要放进生产 `DATA_SOURCES` 清单。
package mockfeed

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/ruoxizhnya/tellurion-contracts/domain/market"

	"tellurion-data/internal/ingest"
)

// ModuleName 是挂载名（= connector 名 = 落库来源）。
const ModuleName = "mockfeed"

// EnabledSetting 是启用开关的配置键（环境变量 `DATA_SOURCE_MOCKFEED_ENABLED`）。
const EnabledSetting = "enabled"

// maxDaysPerFetch 是单次取数的天数上界：夹具本身也不做无界批量。
const maxDaysPerFetch = 5

var (
	registerOnce sync.Once
	registerErr  error
)

// Register 把 mockfeed 登记为可挂载的数据源模块（幂等）。
func Register() error {
	registerOnce.Do(func() {
		registerErr = ingest.RegisterModule(ingest.SourceModule{
			Name:    ModuleName,
			Factory: newAdapter,
		})
	})
	return registerErr
}

// adapter 是夹具本体：一个只服务日线的确定性数据源。
type adapter struct {
	ingest.AdapterBase
}

// compile-time proof: 注册面与运行时面都齐。
var _ ingest.DataSourceAdapter = (*adapter)(nil)

func newAdapter(c ingest.MountContext) (ingest.DataSourceAdapter, error) {
	return &adapter{AdapterBase: ingest.NewAdapterBase(ModuleName, c.Settings.Bool(EnabledSetting))}, nil
}

// SupportedTypes implements ingest.Connector.
func (a *adapter) SupportedTypes() []string { return []string{ingest.DataTypeOHLCDaily} }

// Declarations implements ingest.Connector.
//
// 与 tushare 的日线声明逐字同形（`VisibleAfterClose` + `trade_time` +
// `FreqSpecDaily`）：两条源服务同一 data_type 时，声明面自相矛盾会被
// `DeclarationFor` 当场拒收，夹具不该制造这种噪音。
func (a *adapter) Declarations() []ingest.ConnectorDeclaration {
	return []ingest.ConnectorDeclaration{{
		DataType:      ingest.DataTypeOHLCDaily,
		TimeSemantics: market.VisibleAfterClose,
		VisibleField:  ingest.VisibleFieldTradeTime,
		Frequency:     market.FreqSpecDaily,
	}}
}

// Schema implements ingest.Connector.
func (a *adapter) Schema(dataType string) (ingest.DataSchema, error) {
	if dataType != ingest.DataTypeOHLCDaily {
		return ingest.DataSchema{}, fmt.Errorf("%w: %s does not serve %s", ingest.ErrUnsupported, ModuleName, dataType)
	}
	return ingest.DataSchema{
		DataType: dataType,
		Fields: []ingest.SchemaField{
			{Name: "open", Type: "float", Required: true, Unit: "yuan"},
			{Name: "high", Type: "float", Required: true, Unit: "yuan"},
			{Name: "low", Type: "float", Required: true, Unit: "yuan"},
			{Name: "close", Type: "float", Required: true, Unit: "yuan"},
			{Name: "volume", Type: "float", Required: true, Unit: "share"},
		},
	}, nil
}

// Type implements ingest.DataSourceAdapter.
func (a *adapter) Type() ingest.AdapterType { return ingest.AdapterTypeHTTP }

// RateLimit implements ingest.DataSourceAdapter.
func (a *adapter) RateLimit() ingest.RateLimitConfig { return ingest.RateLimitConfig{} }

// HealthCheck implements ingest.DataSourceAdapter.
func (a *adapter) HealthCheck(context.Context) error {
	if !a.Enabled() {
		return fmt.Errorf("%s: disabled (set DATA_SOURCE_MOCKFEED_ENABLED=true)", ModuleName)
	}
	return nil
}

// Fetch implements ingest.DataSourceAdapter.
//
// 产出**确定性**的合成日线：符号顺序 × 日期顺序，`close = 100 + 序号`。
// 同输入同字节，便于验收用例逐字段断言。
func (a *adapter) Fetch(_ context.Context, req ingest.FetchRequest) (*ingest.FetchResponse, error) {
	if !a.Enabled() {
		return nil, fmt.Errorf("%s: disabled (set DATA_SOURCE_MOCKFEED_ENABLED=true)", ModuleName)
	}
	if err := ingest.Validate(req); err != nil {
		return nil, err
	}
	if req.DataType != ingest.DataTypeOHLCDaily {
		return nil, fmt.Errorf("%w: %s does not serve %s", ingest.ErrUnsupported, ModuleName, req.DataType)
	}
	if len(req.Symbols) == 0 {
		return nil, fmt.Errorf("%s: symbols required (no implicit full-market fetch)", ModuleName)
	}

	days := clampDays(req.StartDate, req.EndDate)
	items := make([]ingest.DataItem, 0, len(req.Symbols)*len(days))
	for _, symbol := range req.Symbols {
		for _, day := range days {
			index := float64(len(items))
			items = append(items, ingest.DataItem{
				Symbol:    symbol,
				TradeTime: day,
				Data: map[string]interface{}{
					"open":   100 + index,
					"high":   101 + index,
					"low":    99 + index,
					"close":  100 + index,
					"volume": 1000 + index,
				},
			})
		}
	}
	return &ingest.FetchResponse{
		Source:    ModuleName,
		Items:     items,
		FetchedAt: time.Now().UTC(),
	}, nil
}

// clampDays 展开 [start, end] 的日粒度序列，最多 maxDaysPerFetch 天。
func clampDays(start, end time.Time) []time.Time {
	if start.IsZero() || end.IsZero() || end.Before(start) {
		return nil
	}
	day := time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, time.UTC)
	out := make([]time.Time, 0, maxDaysPerFetch)
	for !day.After(end) && len(out) < maxDaysPerFetch {
		out = append(out, day)
		day = day.AddDate(0, 0, 1)
	}
	return out
}
