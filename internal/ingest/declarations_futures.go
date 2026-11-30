package ingest

// D-16（`I-V16.P3`）：期货声明面（含乘数与到期日——这两项正是「没有合约主
// 数据就无法解释一行价格」的原因，因此主数据缺失必须拒绝入库）。

import (
	"context"
	"fmt"

	"github.com/ruoxizhnya/tellurion-contracts/domain/market"
)

// FuturesAdapter 是期货声明面。
type FuturesAdapter struct {
	AdapterBase
}

// NewFuturesAdapter 构造期货声明面。Enabled 固定 false。
func NewFuturesAdapter() *FuturesAdapter {
	return &FuturesAdapter{AdapterBase: NewAdapterBase("futures", false)}
}

// Type implements DataSourceAdapter.Type.
func (a *FuturesAdapter) Type() AdapterType { return AdapterTypeHTTP }

// SupportedTypes implements DataSourceAdapter.SupportedTypes.
func (a *FuturesAdapter) SupportedTypes() []string { return []string{DataTypeFutures} }

// Declarations implements Connector.Declarations.
func (a *FuturesAdapter) Declarations() []ConnectorDeclaration {
	return []ConnectorDeclaration{{
		DataType:      DataTypeFutures,
		TimeSemantics: market.VisibleAfterClose,
		VisibleField:  VisibleFieldTradeTime,
		Frequency:     market.FreqSpecDaily,
	}}
}

// Schema implements DataSourceAdapter.Schema.
func (a *FuturesAdapter) Schema(dataType string) (DataSchema, error) {
	if dataType != DataTypeFutures {
		return DataSchema{}, fmt.Errorf("%w: futures does not serve %s", ErrUnsupported, dataType)
	}
	return DataSchema{
		DataType: DataTypeFutures,
		Fields: []SchemaField{
			{Name: "contract_id", Type: "string", Required: true},
			{Name: "multiplier", Type: "float", Required: false},
			{Name: "maturity_date", Type: "date", Required: false},
			{Name: "settlement", Type: "float", Required: false},
		},
	}, nil
}

// Fetch implements DataSourceAdapter.Fetch：本轮未启用真实请求。
func (a *FuturesAdapter) Fetch(_ context.Context, req FetchRequest) (*FetchResponse, error) {
	if err := Validate(req); err != nil {
		return nil, err
	}
	if req.DataType != DataTypeFutures {
		return nil, fmt.Errorf("%w: futures: %s", ErrUnsupported, req.DataType)
	}
	return nil, fmt.Errorf("%w: futures: 本轮只做声明与主数据校验，未启用真实外部请求", ErrUnsupported)
}

// Ingest 校验一批期货行的合约主数据（`contract_id`）。
func (a *FuturesAdapter) Ingest(rows []DataItem) error {
	return requireContractMaster("futures", rows, "contract_id")
}

// HealthCheck implements DataSourceAdapter.HealthCheck.
func (a *FuturesAdapter) HealthCheck(context.Context) error {
	return fmt.Errorf("%w: futures: 未启用真实外部请求", ErrUpstreamUnavailable)
}

// RateLimit implements DataSourceAdapter.RateLimit.
func (a *FuturesAdapter) RateLimit() RateLimitConfig { return RateLimitConfig{} }

// String renders a debug-friendly summary.
func (a *FuturesAdapter) String() string { return "FuturesAdapter{name=" + a.Name() + "}" }

// compile-time proof: this connector satisfies the runtime contract.
var _ DataSourceAdapter = (*FuturesAdapter)(nil)
