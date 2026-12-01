// Package altfeed 是「第二数据源无缝挂载」验收用的**第二个**合成源（ADR-0016）。
//
// 它存在的理由，与 `internal/sources/mockfeed` 刻意不同：
//
//   - mockfeed 证明「登记 + 挂载这条路走得通」，但它的 wire 形状与 tushare
//     **同形**（同字段名、同单位、同缺失模式）；
//   - altfeed 证明的是更硬的那件事：**形状真的不一样**的源也能只靠登记 +
//     配置接进来——字段名是 `d/po/ph/pl/pc/vol_lot/amt_k`、数值是字符串、
//     成交量按「手」、成交额按「千元」、成交额允许整天未披露（空串）。
//
// 换算点只有一处：本包的 `parseRaw`。`DataItem.Data` 出去时已经是规范层
// 形状（价位元 / 成交量股 / 成交额元），于是**下游（闸门、写面、读面、回测）
// 不需要知道上游长什么样**。这正是验收要证明的那句话。
//
// 默认**关闸**：只有显式 `DATA_SOURCE_ALTFEED_ENABLED=true` 才启用；它产出
// 确定性合成日线，只用于验收 / 联调，不要放进生产 `DATA_SOURCES` 清单，
// 也不要把它的数据写进生产库（ADR-0016「验证不碰生产表」）。
package altfeed

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ruoxizhnya/tellurion-contracts/domain/market"

	"tellurion-data/internal/ingest"
)

// ModuleName 是挂载名（= connector 名 = 链上的坐标）。
const ModuleName = "altfeed"

// EnabledSetting 是启用开关的配置键（环境变量 `DATA_SOURCE_ALTFEED_ENABLED`）。
const EnabledSetting = "enabled"

// maxDaysPerFetch 是单次取数的天数上界（夹具不做无界批量）。
const maxDaysPerFetch = 10

// 两个固定标的，用来把「同一源里的两种披露模式」都走到：
//   - SymbolFull  每天都有成交额（`amt_k` 为数值）；
//   - SymbolPartial 偶数序号的交易日成交额**未披露**（`amt_k` 空串）。
const (
	SymbolFull    = "600000.SH"
	SymbolPartial = "600001.SH"
)

var (
	registerOnce sync.Once
	registerErr  error
)

// Register 把 altfeed 登记为可挂载的数据源模块（幂等）。
func Register() error {
	registerOnce.Do(func() {
		registerErr = ingest.RegisterModule(ingest.SourceModule{
			Name:    ModuleName,
			Factory: newAdapter,
		})
	})
	return registerErr
}

// rawBar 是**源侧**的原始记录形状，故意与本仓规范层不同：
// 日期是 `YYYYMMDD` 紧凑串、数值都是字符串（上游 HTTP 接口的常见形态）、
// 成交量按手（`vol_lot`）、成交额按千元（`amt_k`，空串 = 未披露）。
//
// 它不进注册面（`Schema` 声明的是规范层），只活在本包的解析函数里。
type rawBar struct {
	D      string `json:"d"`
	PO     string `json:"po"`
	PH     string `json:"ph"`
	PL     string `json:"pl"`
	PC     string `json:"pc"`
	VolLot string `json:"vol_lot"`
	AmtK   string `json:"amt_k"`
	TD     string `json:"td"`
}

// adapter 是夹具本体。
type adapter struct {
	ingest.AdapterBase
	// volumeScale 是「手 → 股」的换算系数；它同时进声明（Schema 的 Scale）和
	// 换算（parseRaw 走 SchemaField.Convert），两边只有一个来源。
	volumeScale float64
	// fields 是本模块自己的规范层声明（含 Scale），Fetch 换算时按它走。
	fields map[string]ingest.SchemaField
}

// compile-time proof：注册面 4 方法 + 运行时面 9 方法都齐。
var _ ingest.DataSourceAdapter = (*adapter)(nil)

func newAdapter(c ingest.MountContext) (ingest.DataSourceAdapter, error) {
	return newScaledAdapter(ModuleName, c.Settings.Bool(EnabledSetting), DefaultVolumeScale), nil
}

// DefaultVolumeScale 是「手 → 股」的默认换算系数（1 手 = 100 股）。
const DefaultVolumeScale = 100

// newScaledAdapter 造一个换算系数可替换的夹具（用例用它证明换算真的读声明）。
func newScaledAdapter(name string, enabled bool, volumeScale float64) *adapter {
	return &adapter{
		AdapterBase: ingest.NewAdapterBase(name, enabled),
		volumeScale: volumeScale,
		fields:      fieldsFor(volumeScale),
	}
}

// fieldsFor 造规范层字段声明：换算是声明的一部分（SourceUnit + Scale）。
func fieldsFor(volumeScale float64) map[string]ingest.SchemaField {
	schema := schemaFor(volumeScale)
	fields := make(map[string]ingest.SchemaField, len(schema.Fields))
	for _, field := range schema.Fields {
		fields[field.Name] = field
	}
	return fields
}

// SupportedTypes implements ingest.Connector.
func (a *adapter) SupportedTypes() []string { return []string{ingest.DataTypeOHLCDaily} }

// Declarations implements ingest.Connector.
//
// 与既有日线源**必须同语义**（`VisibleAfterClose` + `trade_time` + 日频）：
// 同一个 data_type 两条声明对不上时，`Registry.DeclarationFor` 会当场
// `ErrDeclarationMismatch` 拒收（`gate.go`）——这是**设计正确**的一面，
// altfeed 不制造这种噪音。
func (a *adapter) Declarations() []ingest.ConnectorDeclaration {
	return []ingest.ConnectorDeclaration{{
		DataType:      ingest.DataTypeOHLCDaily,
		TimeSemantics: market.VisibleAfterClose,
		VisibleField:  ingest.VisibleFieldTradeTime,
		Frequency:     market.FreqSpecDaily,
	}}
}

// Schema implements ingest.Connector.
//
// 声明的是**规范层**形状（`DataItem.Data` 的键与单位），不是 rawBar 的字面
// 形状：注册面回答「这个源交给下游的是什么」，不是「上游原始报文长什么样」。
// 单位口径与 `market.OHLCV` 一致（元 / 股），换算在 `parseRaw` 一处完成。
func (a *adapter) Schema(dataType string) (ingest.DataSchema, error) {
	if dataType != ingest.DataTypeOHLCDaily {
		return ingest.DataSchema{}, fmt.Errorf("%w: %s does not serve %s", ingest.ErrUnsupported, a.Name(), dataType)
	}
	return schemaFor(a.volumeScale), nil
}

// schemaFor 是单位声明的**唯一来源**：`parseRaw` 从同一份声明里取 Scale 做换算。
func schemaFor(volumeScale float64) ingest.DataSchema {
	return ingest.DataSchema{
		DataType: ingest.DataTypeOHLCDaily,
		Fields: []ingest.SchemaField{
			{Name: "open", Type: "float", Required: true, Unit: "yuan"},
			{Name: "high", Type: "float", Required: true, Unit: "yuan"},
			{Name: "low", Type: "float", Required: true, Unit: "yuan"},
			{Name: "close", Type: "float", Required: true, Unit: "yuan"},
			// 源侧按「手」报量，规范层按「股」：换算系数写在声明里，代码只调 Convert。
			{Name: "volume", Type: "float", Required: true, Unit: "share", SourceUnit: "lot", Scale: volumeScale},
			{Name: "turnover", Type: "float", Required: false, Unit: "yuan", SourceUnit: "thousand_yuan", Scale: 1000},
			// trade_days 是「上市以来第几个交易日」：本夹具自带这一列，
			// 于是干净标的能走完整读面；不提供它的源会撞上兼容读面的
			// NULL 容忍问题（ADR-0016 记录的裂缝）。
			{Name: "trade_days", Type: "int", Required: false},
		},
	}
}

// Type implements ingest.DataSourceAdapter.
func (a *adapter) Type() ingest.AdapterType { return ingest.AdapterTypeHTTP }

// RateLimit implements ingest.DataSourceAdapter.
func (a *adapter) RateLimit() ingest.RateLimitConfig { return ingest.RateLimitConfig{} }

// HealthCheck implements ingest.DataSourceAdapter.
func (a *adapter) HealthCheck(context.Context) error {
	if !a.Enabled() {
		return fmt.Errorf("%s: disabled (set DATA_SOURCE_ALTFEED_ENABLED=true)", ModuleName)
	}
	return nil
}

// Fetch implements ingest.DataSourceAdapter.
//
// 产出**确定性**序列：第 i 个交易日 close = 50 + i（字符串 "50.00" 起）、
// 成交量 = 1000 + i 手、成交额 = (i+1) × 7 千元。同输入同字节，便于用例
// 逐字段断言，也便于回测腿核对成交价。
func (a *adapter) Fetch(_ context.Context, req ingest.FetchRequest) (*ingest.FetchResponse, error) {
	if !a.Enabled() {
		return nil, fmt.Errorf("%s: disabled (set DATA_SOURCE_ALTFEED_ENABLED=true)", ModuleName)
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
	dropped := 0
	for _, symbol := range req.Symbols {
		for i, day := range days {
			parsed, err := parseRaw(syntheticRaw(symbol, i, day), a.fields)
			if err != nil {
				// 源侧形态坏掉的行不写「半条」：跳过并计数，由 Metadata 显式
				// 暴露（静默丢行与「本来就没有这一天」必须可分辨）。
				dropped++
				continue
			}
			items = append(items, ingest.DataItem{
				Symbol:    symbol,
				TradeTime: parsed.date,
				Data:      parsed.data,
			})
		}
	}
	resp := &ingest.FetchResponse{
		Source:    ModuleName,
		Items:     items,
		FetchedAt: time.Now().UTC(),
	}
	if dropped > 0 {
		resp.Metadata = map[string]interface{}{"dropped_rows": dropped}
	}
	return resp, nil
}

// canonicalBar 是「一条已换算到规范层」的 bar。
type canonicalBar struct {
	date time.Time
	data map[string]interface{}
}

// parseRaw 是本包**唯一的换算点**：源侧字符串 + 手 / 千元 → 规范层 float + 股 / 元。
//
// 缺失语义（与写面约定一致）：
//   - `amt_k` 空串或不可解析 ⇒ **不写** `turnover` 键（未披露 ≠ 成交额 0）；
//   - 价格 / 成交量缺了就解析不出这条 bar，返回错误由调用方计数丢弃。
func parseRaw(r rawBar, fields map[string]ingest.SchemaField) (canonicalBar, error) {
	date, err := time.Parse("20060102", strings.TrimSpace(r.D))
	if err != nil {
		return canonicalBar{}, fmt.Errorf("%s: date %q is not YYYYMMDD: %w", ModuleName, r.D, err)
	}
	open, err := parseDecimal("po", r.PO)
	if err != nil {
		return canonicalBar{}, err
	}
	high, err := parseDecimal("ph", r.PH)
	if err != nil {
		return canonicalBar{}, err
	}
	low, err := parseDecimal("pl", r.PL)
	if err != nil {
		return canonicalBar{}, err
	}
	close, err := parseDecimal("pc", r.PC)
	if err != nil {
		return canonicalBar{}, err
	}
	volLot, err := parseDecimal("vol_lot", r.VolLot)
	if err != nil {
		return canonicalBar{}, err
	}
	// 换算只走声明：系数写在 schemaFor 的 Scale 里，这里不许再出现常数。
	data := map[string]interface{}{
		"open":   open,
		"high":   high,
		"low":    low,
		"close":  close,
		"volume": fields["volume"].Convert(volLot),
	}
	if strings.TrimSpace(r.AmtK) != "" {
		amt, err := parseDecimal("amt_k", r.AmtK)
		if err != nil {
			return canonicalBar{}, err
		}
		data["turnover"] = fields["turnover"].Convert(amt)
	}
	if strings.TrimSpace(r.TD) != "" {
		days, err := strconv.Atoi(strings.TrimSpace(r.TD))
		if err != nil {
			return canonicalBar{}, fmt.Errorf("%s: field %q value %q is not an integer: %w", ModuleName, "td", r.TD, err)
		}
		data["trade_days"] = days
	}
	return canonicalBar{date: date, data: data}, nil
}

// parseDecimal 解析源侧的字符串数值（空串 / 非数字都是错误，不折 0）。
func parseDecimal(field, raw string) (float64, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, fmt.Errorf("%s: field %q is empty", ModuleName, field)
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return 0, fmt.Errorf("%s: field %q value %q is not numeric: %w", ModuleName, field, raw, err)
	}
	return v, nil
}

// syntheticRaw 造一条源侧记录（字符串形状）。
//
// 第 i 个交易日：close = 50+i，open = close-0.5，high = close+1，low = close-1.5，
// vol_lot = 1000+i；`SymbolPartial` 的偶数日 `amt_k` 为空串（未披露）。
func syntheticRaw(symbol string, i int, day time.Time) rawBar {
	base := 50 + float64(i)
	amount := ""
	if symbol != SymbolPartial || i%2 == 1 {
		amount = strconv.FormatFloat(float64(i+1)*7, 'f', 2, 64)
	}
	return rawBar{
		D:      day.Format("20060102"),
		PO:     strconv.FormatFloat(base-0.5, 'f', 2, 64),
		PH:     strconv.FormatFloat(base+1, 'f', 2, 64),
		PL:     strconv.FormatFloat(base-1.5, 'f', 2, 64),
		PC:     strconv.FormatFloat(base, 'f', 2, 64),
		VolLot: strconv.FormatFloat(float64(1000+i), 'f', 2, 64),
		AmtK:   amount,
		TD:     strconv.Itoa(i + 1),
	}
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
