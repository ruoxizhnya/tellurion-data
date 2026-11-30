package ingest

// D-16（`I-V16.P3`）：海外资产声明面。主数据是「标的 ↔ 币种」映射：没有币种
// 就无法把价格折算到同一口径，因此两者都算主数据，缺任一即拒绝入库。

import (
	"context"
	"fmt"

	"github.com/ruoxizhnya/tellurion-contracts/domain/market"
)

// OverseasAdapter 是海外资产声明面。
type OverseasAdapter struct {
	AdapterBase
}

// NewOverseasAdapter 构造海外资产声明面。Enabled 固定 false。
func NewOverseasAdapter() *OverseasAdapter {
	return &OverseasAdapter{AdapterBase: NewAdapterBase("overseas", false)}
}

// Type implements DataSourceAdapter.Type.
func (a *OverseasAdapter) Type() AdapterType { return AdapterTypeHTTP }

// SupportedTypes implements DataSourceAdapter.SupportedTypes.
func (a *OverseasAdapter) SupportedTypes() []string { return []string{DataTypeOverseas} }

// Declarations implements Connector.Declarations.
func (a *OverseasAdapter) Declarations() []ConnectorDeclaration {
	return []ConnectorDeclaration{{
		DataType:      DataTypeOverseas,
		TimeSemantics: market.VisibleAfterClose,
		VisibleField:  VisibleFieldTradeTime,
		Frequency:     market.FreqSpecDaily,
	}}
}

// Schema implements DataSourceAdapter.Schema.
func (a *OverseasAdapter) Schema(dataType string) (DataSchema, error) {
	if dataType != DataTypeOverseas {
		return DataSchema{}, fmt.Errorf("%w: overseas does not serve %s", ErrUnsupported, dataType)
	}
	return DataSchema{
		DataType: DataTypeOverseas,
		Fields: []SchemaField{
			{Name: "symbol", Type: "string", Required: true},
			{Name: "currency", Type: "string", Required: true},
			{Name: "trade_date", Type: "date", Required: false},
			{Name: "close", Type: "float", Required: false},
		},
	}, nil
}

// Fetch implements DataSourceAdapter.Fetch：本轮未启用真实请求。
func (a *OverseasAdapter) Fetch(_ context.Context, req FetchRequest) (*FetchResponse, error) {
	if err := Validate(req); err != nil {
		return nil, err
	}
	if req.DataType != DataTypeOverseas {
		return nil, fmt.Errorf("%w: overseas: %s", ErrUnsupported, req.DataType)
	}
	return nil, fmt.Errorf("%w: overseas: 本轮只做声明与主数据校验，未启用真实外部请求", ErrUnsupported)
}

// Ingest 校验一批海外行的主数据（`symbol` + `currency`）。
func (a *OverseasAdapter) Ingest(rows []DataItem) error {
	return requireContractMaster("overseas", rows, "symbol", "currency")
}

// HealthCheck implements DataSourceAdapter.HealthCheck.
func (a *OverseasAdapter) HealthCheck(context.Context) error {
	return fmt.Errorf("%w: overseas: 未启用真实外部请求", ErrUpstreamUnavailable)
}

// RateLimit implements DataSourceAdapter.RateLimit.
func (a *OverseasAdapter) RateLimit() RateLimitConfig { return RateLimitConfig{} }

// String renders a debug-friendly summary.
func (a *OverseasAdapter) String() string { return "OverseasAdapter{name=" + a.Name() + "}" }

// compile-time proof: this connector satisfies the runtime contract.
var _ DataSourceAdapter = (*OverseasAdapter)(nil)
