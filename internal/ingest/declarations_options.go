package ingest

// D-16（`I-V16.P3`）：期权/可转债/期货/海外四类新资产的**声明用** connector。
//
// 本轮只做两件事：① 让四类资产在注册面上有声明（数据源、可见语义、频率、
// wire schema）；② 入库前校验合约主数据齐备，缺主数据**拒绝**并点名字段。
// 不启用真实外部请求（`Enabled()` = false，`Fetch` 返回 `ErrUnsupported`），
// 真实取数与写面随升契 / 合约主数据写面另单。
//
// 为什么 DataType 是本包的前向常量：契约 `dataprotocol` 今天只有 15 个 wire
// data_type，没有期权/可转债/期货/海外这四个。取值先在本地定义并**逐字对齐
// 目标契约**（ADR-050 R5「先本仓落模型、升契后换别名」同法），升契后这里改成
// `dataprotocol.DataTypeOptions` 之类的别名即可，落库值与声明面零漂移。

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/ruoxizhnya/tellurion-contracts/domain/market"
)

// 四类新资产的前向 wire data_type（contracts 尚无对应常量，待升契）。
const (
	DataTypeOptions     = "options"
	DataTypeConvertible = "convertible"
	DataTypeFutures     = "futures"
	DataTypeOverseas    = "overseas"
)

// ErrContractMasterMissing 是「缺合约主数据」的哨兵：主数据（D-14 的
// `market.contracts` / 标的映射）没有时，新资产行**不得入库**——否则会出现
// 一张没有乘数、没有到期日的合约，下游无法判定它是什么。
var ErrContractMasterMissing = errors.New("ingest: contract master data missing")

// requireContractMaster 校验一批新资产行是否带齐主数据字段。
//
// 错误里点名**具体字段与行号**：只说「缺主数据」等于让运维自己去猜是哪一个
// 字段；点名之后可以直接对着上游报文修。
func requireContractMaster(asset string, rows []DataItem, required ...string) error {
	for i, row := range rows {
		for _, field := range required {
			v, ok := row.Data[field]
			if !ok || v == nil || strings.TrimSpace(fmt.Sprint(v)) == "" {
				return fmt.Errorf("%w: %s 第 %d 行缺主数据字段 %q", ErrContractMasterMissing, asset, i+1, field)
			}
		}
	}
	return nil
}

// OptionsAdapter 是期权声明面（标的：单只期权合约）。
type OptionsAdapter struct {
	AdapterBase
}

// NewOptionsAdapter 构造期权声明面。Enabled 固定 false：本轮不发真实请求。
func NewOptionsAdapter() *OptionsAdapter {
	return &OptionsAdapter{AdapterBase: NewAdapterBase("options", false)}
}

// Type implements DataSourceAdapter.Type.
func (a *OptionsAdapter) Type() AdapterType { return AdapterTypeHTTP }

// SupportedTypes implements DataSourceAdapter.SupportedTypes.
func (a *OptionsAdapter) SupportedTypes() []string { return []string{DataTypeOptions} }

// Declarations implements Connector.Declarations.
func (a *OptionsAdapter) Declarations() []ConnectorDeclaration {
	return []ConnectorDeclaration{{
		DataType:      DataTypeOptions,
		TimeSemantics: market.VisibleAfterClose,
		VisibleField:  VisibleFieldTradeTime,
		Frequency:     market.FreqSpecDaily,
	}}
}

// Schema implements DataSourceAdapter.Schema（wire 形状，非落库列）。
func (a *OptionsAdapter) Schema(dataType string) (DataSchema, error) {
	if dataType != DataTypeOptions {
		return DataSchema{}, fmt.Errorf("%w: options does not serve %s", ErrUnsupported, dataType)
	}
	return DataSchema{
		DataType: DataTypeOptions,
		Fields: []SchemaField{
			{Name: "contract_id", Type: "string", Required: true},
			{Name: "strike", Type: "float", Required: false, Unit: "yuan"},
			{Name: "maturity_date", Type: "date", Required: false},
			{Name: "premium", Type: "float", Required: false, Unit: "yuan"},
			{Name: "volume", Type: "float", Required: false, Unit: "share"},
			{Name: "open_interest", Type: "float", Required: false, Unit: "share"},
		},
	}, nil
}

// Fetch implements DataSourceAdapter.Fetch：本轮未启用真实请求。
func (a *OptionsAdapter) Fetch(_ context.Context, req FetchRequest) (*FetchResponse, error) {
	if err := Validate(req); err != nil {
		return nil, err
	}
	if req.DataType != DataTypeOptions {
		return nil, fmt.Errorf("%w: options: %s", ErrUnsupported, req.DataType)
	}
	return nil, fmt.Errorf("%w: options: 本轮只做声明与主数据校验，未启用真实外部请求", ErrUnsupported)
}

// Ingest 校验一批期权行的合约主数据（`contract_id`）。
func (a *OptionsAdapter) Ingest(rows []DataItem) error {
	return requireContractMaster("options", rows, "contract_id")
}

// HealthCheck implements DataSourceAdapter.HealthCheck.
func (a *OptionsAdapter) HealthCheck(context.Context) error {
	return fmt.Errorf("%w: options: 未启用真实外部请求", ErrUpstreamUnavailable)
}

// RateLimit implements DataSourceAdapter.RateLimit.
func (a *OptionsAdapter) RateLimit() RateLimitConfig { return RateLimitConfig{} }

// String renders a debug-friendly summary.
func (a *OptionsAdapter) String() string { return "OptionsAdapter{name=" + a.Name() + "}" }

// compile-time proof: this connector satisfies the runtime contract.
var _ DataSourceAdapter = (*OptionsAdapter)(nil)
