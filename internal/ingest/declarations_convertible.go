package ingest

// D-16（`I-V16.P3`）：可转债声明面。与期权同批（共享 `declarations_options.go`
// 的前向取值与主数据校验），本轮只做声明与主数据拒收，不发真实请求。

import (
	"context"
	"fmt"

	"github.com/ruoxizhnya/tellurion-contracts/domain/market"
)

// ConvertibleAdapter 是可转债声明面。
type ConvertibleAdapter struct {
	AdapterBase
}

// NewConvertibleAdapter 构造可转债声明面。Enabled 固定 false。
func NewConvertibleAdapter() *ConvertibleAdapter {
	return &ConvertibleAdapter{AdapterBase: NewAdapterBase("convertible", false)}
}

// Type implements DataSourceAdapter.Type.
func (a *ConvertibleAdapter) Type() AdapterType { return AdapterTypeHTTP }

// SupportedTypes implements DataSourceAdapter.SupportedTypes.
func (a *ConvertibleAdapter) SupportedTypes() []string { return []string{DataTypeConvertible} }

// Declarations implements Connector.Declarations.
func (a *ConvertibleAdapter) Declarations() []ConnectorDeclaration {
	return []ConnectorDeclaration{{
		DataType:      DataTypeConvertible,
		TimeSemantics: market.VisibleAfterClose,
		VisibleField:  VisibleFieldTradeTime,
		Frequency:     market.FreqSpecDaily,
	}}
}

// Schema implements DataSourceAdapter.Schema.
func (a *ConvertibleAdapter) Schema(dataType string) (DataSchema, error) {
	if dataType != DataTypeConvertible {
		return DataSchema{}, fmt.Errorf("%w: convertible does not serve %s", ErrUnsupported, dataType)
	}
	return DataSchema{
		DataType: DataTypeConvertible,
		Fields: []SchemaField{
			{Name: "contract_id", Type: "string", Required: true},
			{Name: "conversion_price", Type: "float", Required: false, Unit: "yuan"},
			{Name: "maturity_date", Type: "date", Required: false},
			{Name: "underlying_symbol", Type: "string", Required: false},
		},
	}, nil
}

// Fetch implements DataSourceAdapter.Fetch：本轮未启用真实请求。
func (a *ConvertibleAdapter) Fetch(_ context.Context, req FetchRequest) (*FetchResponse, error) {
	if err := Validate(req); err != nil {
		return nil, err
	}
	if req.DataType != DataTypeConvertible {
		return nil, fmt.Errorf("%w: convertible: %s", ErrUnsupported, req.DataType)
	}
	return nil, fmt.Errorf("%w: convertible: 本轮只做声明与主数据校验，未启用真实外部请求", ErrUnsupported)
}

// Ingest 校验一批可转债行的合约主数据（`contract_id`）。
func (a *ConvertibleAdapter) Ingest(rows []DataItem) error {
	return requireContractMaster("convertible", rows, "contract_id")
}

// HealthCheck implements DataSourceAdapter.HealthCheck.
func (a *ConvertibleAdapter) HealthCheck(context.Context) error {
	return fmt.Errorf("%w: convertible: 未启用真实外部请求", ErrUpstreamUnavailable)
}

// RateLimit implements DataSourceAdapter.RateLimit.
func (a *ConvertibleAdapter) RateLimit() RateLimitConfig { return RateLimitConfig{} }

// String renders a debug-friendly summary.
func (a *ConvertibleAdapter) String() string {
	return "ConvertibleAdapter{name=" + a.Name() + "}"
}

// compile-time proof: this connector satisfies the runtime contract.
var _ DataSourceAdapter = (*ConvertibleAdapter)(nil)
