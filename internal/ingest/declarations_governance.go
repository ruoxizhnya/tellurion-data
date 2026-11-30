package ingest

// 治理事件源（`I-V31.P1` / E-V31-1）：把公告类源里的**处罚**与**解禁**两类事件
// 结构化，并给出主数据与时间约束。
//
// 边界（派单 §D-19）：
//   - 只做「事件源 + 声明 + 解析」：名单裁决归 risk（`I-V31.P2`），本包不判谁该进黑名单；
//   - wire 类型复用 `announcements`（`declarations_juchao.go` 的公告口径），
//     不引入仓外未定义的 data_type；两类事件用 `ann_type`
//     （`governance_penalty` / `governance_unlock`）区分；
//   - 源失败不得返回空列表成功：必须给出「不可用」标记并让调用方 fail-closed
//     （下游禁止把「没取到」当成「没有治理事件」而默认放行）。
//
// 与 juchao 的关系：本 adapter 默认包一个 `JuchaoAdapter` 作为公告源，
// 只复用它的取数与公告字段口径；分类、主数据与时间校验在本文件完成。

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/ruoxizhnya/tellurion-contracts/domain/market"
)

// 治理事件类别（`ann_type` 的后缀）。
const (
	// GovernanceEventPenalty 是处罚类事件（行政处罚 / 立案 / 警示函 / 监管措施等）。
	GovernanceEventPenalty = "penalty"
	// GovernanceEventUnlock 是解禁类事件（限售股解禁 / 解除限售等）。
	GovernanceEventUnlock = "unlock"

	governanceAnnTypePrefix = "governance_"
)

// 治理源的显式失败语义。errors.Is 分诊。
var (
	// ErrGovernanceEventInvalid 表示事件字段不完整或形状不合法。
	ErrGovernanceEventInvalid = errors.New("ingest: governance event is invalid")
	// ErrGovernanceMasterMissing 表示事件标的未命中主数据；未命中即拒绝，不猜。
	ErrGovernanceMasterMissing = errors.New("ingest: governance event symbol is not in the instrument master")
	// ErrGovernanceTimeMissing 表示事件缺公告时间；缺时间不能入库（PIT 锚点缺失）。
	ErrGovernanceTimeMissing = errors.New("ingest: governance event has no announcement time")
	// ErrGovernanceUnavailable 表示治理源不可用；它是「不可用」，不是「空结果」。
	ErrGovernanceUnavailable = errors.New("ingest: governance source is unavailable")
)

// GovernanceMaster 判定一个规范标的是否在主数据里。
//
// nil 表示「主数据不可用」：此时任何事件都拒绝入库（fail-closed），
// 与「主数据里没有这只票」走同一个错误，调用方必须补齐主数据后重跑。
type GovernanceMaster func(symbol string) bool

// GovernanceField 是某类治理事件的一个字段规格（供声明/文档/测试对拍）。
type GovernanceField struct {
	Name     string
	Required bool
	Desc     string
}

// GovernanceEventFields 返回某一类治理事件的字段清单。
//
// 两类事件共享「公告身份 + 标的 + 标题 + 公告时间 + 事件类型」五个必填字段；
// 类别本身由 `ann_type` 承载（`governance_penalty` / `governance_unlock`），
// 公告源没有结构化的二级类别列时不强行必填，避免逼人编值。
func GovernanceEventFields(kind string) []GovernanceField {
	switch kind {
	case GovernanceEventPenalty, GovernanceEventUnlock:
	default:
		return nil
	}
	return []GovernanceField{
		{Name: "ann_id", Required: true, Desc: "公告唯一 id（落 announcements.ann_id）"},
		{Name: "symbol", Required: true, Desc: "规范标的代码，必须命中主数据"},
		{Name: "ann_title", Required: true, Desc: "公告标题（事件分类依据）"},
		{Name: "ann_time", Required: true, Desc: "公告时间 / 知识时间（PIT 锚点）"},
		{Name: "ann_type", Required: true, Desc: "governance_penalty / governance_unlock"},
		{Name: "pdf_url", Required: false, Desc: "公告原文地址"},
	}
}

// GovernanceEvent 是一条结构化的治理事件。
type GovernanceEvent struct {
	Kind        string
	AnnID       string
	Symbol      string
	Title       string
	AnnouncedAt time.Time
	AnnType     string
	PDFURL      string
}

// penaltyKeywords / unlockKeywords 是标题分类词表。
//
// 先判处罚再判解禁：同一标题同时命中两类时（如「处罚及限售解禁公告」）
// 按更严格的一类落账，避免解禁把处罚盖过去。
var (
	penaltyKeywords = []string{"行政处罚", "处罚", "立案", "警示函", "监管措施", "纪律处分"}
	unlockKeywords  = []string{"解禁", "解除限售", "限售股上市流通", "限售股份上市"}
)

// ClassifyGovernanceTitle 按标题判定治理事件类别；两类都不是时 ok=false。
func ClassifyGovernanceTitle(title string) (kind string, ok bool) {
	text := strings.TrimSpace(title)
	if text == "" {
		return "", false
	}
	for _, keyword := range penaltyKeywords {
		if strings.Contains(text, keyword) {
			return GovernanceEventPenalty, true
		}
	}
	for _, keyword := range unlockKeywords {
		if strings.Contains(text, keyword) {
			return GovernanceEventUnlock, true
		}
	}
	return "", false
}

// ParseGovernanceItem 把一条公告解析成治理事件。
//
// 返回值 ok=false 表示「不是治理事件」（无关公告，正常跳过）；ok=true 且 err!=nil
// 表示「是治理事件但字段不合规」，调用方必须整批拒绝而不是静默丢弃。
func ParseGovernanceItem(item DataItem, master GovernanceMaster) (GovernanceEvent, bool, error) {
	title := dataString(item.Data, "ann_title")
	kind, ok := ClassifyGovernanceTitle(title)
	if !ok {
		return GovernanceEvent{}, false, nil
	}

	symbol := strings.TrimSpace(item.Symbol)
	if symbol == "" {
		return GovernanceEvent{}, true, fmt.Errorf("%w: %s event has an empty symbol", ErrGovernanceMasterMissing, kind)
	}
	if master == nil {
		return GovernanceEvent{}, true, fmt.Errorf("%w: master data is unavailable (symbol %s)", ErrGovernanceMasterMissing, symbol)
	}
	if !master(symbol) {
		return GovernanceEvent{}, true, fmt.Errorf("%w: %s", ErrGovernanceMasterMissing, symbol)
	}

	annID := dataString(item.Data, "ann_id")
	if annID == "" {
		return GovernanceEvent{}, true, fmt.Errorf("%w: %s event %s has no ann_id", ErrGovernanceEventInvalid, kind, symbol)
	}
	announcedAt := item.TradeTime
	if announcedAt.IsZero() {
		announcedAt = dataTime(item.Data, "ann_time")
	}
	if announcedAt.IsZero() {
		return GovernanceEvent{}, true, fmt.Errorf("%w: %s event %s/%s", ErrGovernanceTimeMissing, kind, symbol, annID)
	}

	return GovernanceEvent{
		Kind:        kind,
		AnnID:       annID,
		Symbol:      symbol,
		Title:       title,
		AnnouncedAt: announcedAt.UTC(),
		AnnType:     governanceAnnTypePrefix + kind,
		PDFURL:      dataString(item.Data, "pdf_url"),
	}, true, nil
}

// DataItem 把事件还原成公告 wire 形状（落 `announcements` 表）。
func (e GovernanceEvent) DataItem() DataItem {
	return DataItem{
		Symbol:    e.Symbol,
		TradeTime: e.AnnouncedAt,
		Data: map[string]interface{}{
			"ann_id":    e.AnnID,
			"ann_title": e.Title,
			"ann_time":  e.AnnouncedAt,
			"ann_type":  e.AnnType,
			"pdf_url":   e.PDFURL,
		},
	}
}

// GovernanceNormalizer 是治理事件的 ETL 归一化器：字段已由 ParseGovernanceItem
// 校验，这里只做装箱；Data==nil 的「跳过」语义不适用于已校验事件。
func GovernanceNormalizer(item DataItem, source, dataType string) UnifiedDataPoint {
	return NewUnifiedDataPoint(item.Symbol, source, dataType, item.TradeTime, time.Time{}, item.Data)
}

// announcementSource 是治理源依赖的取数面（默认 juchao）。
type announcementSource interface {
	Fetch(ctx context.Context, req FetchRequest) (*FetchResponse, error)
}

// GovernanceAdapter 是治理事件 connector：注册面与运行时面同一个对象。
//
// 默认 `Enabled()==false`：内置装配不自动启用一条会出网的治理链；
// 装配方用 `WithGovernanceSource` + `WithGovernanceMaster` 显式启用。
type GovernanceAdapter struct {
	AdapterBase
	source announcementSource
	master GovernanceMaster
}

// GovernanceOption 是治理 adapter 的装配选项。
type GovernanceOption func(*GovernanceAdapter)

// WithGovernanceSource 注入公告源并启用 adapter（nil 表示关闸）。
func WithGovernanceSource(source announcementSource) GovernanceOption {
	return func(a *GovernanceAdapter) {
		a.source = source
		a.SetEnabled(source != nil)
	}
}

// WithGovernanceMaster 注入标的主数据判定。
func WithGovernanceMaster(master GovernanceMaster) GovernanceOption {
	return func(a *GovernanceAdapter) { a.master = master }
}

// NewGovernanceAdapter 构造治理 connector；默认源是 juchao（但默认不启用）。
func NewGovernanceAdapter(opts ...GovernanceOption) *GovernanceAdapter {
	a := &GovernanceAdapter{
		AdapterBase: NewAdapterBase("governance", false),
		source:      NewJuchaoAdapter(),
	}
	for _, opt := range opts {
		opt(a)
	}
	return a
}

// Type implements DataSourceAdapter.Type.
func (a *GovernanceAdapter) Type() AdapterType { return AdapterTypeHTTP }

// SupportedTypes implements DataSourceAdapter.SupportedTypes.
func (a *GovernanceAdapter) SupportedTypes() []string { return []string{DataTypeAnnounce} }

// Declarations implements Connector.Declarations：与 juchao 同一条公告口径。
func (a *GovernanceAdapter) Declarations() []ConnectorDeclaration {
	return []ConnectorDeclaration{
		{
			DataType:      DataTypeAnnounce,
			TimeSemantics: market.VisibleOnAnnouncementDay,
			VisibleField:  "ann_time",
			Frequency:     market.FreqSpecEvent,
		},
	}
}

// Schema implements DataSourceAdapter.Schema：wire 形状就是 announcements，
// 治理专属字段（类别）由本文件的解析层承载，不另造 wire 列。
func (a *GovernanceAdapter) Schema(dataType string) (DataSchema, error) {
	if dataType != DataTypeAnnounce {
		return DataSchema{}, fmt.Errorf("%w: governance does not serve %s", ErrUnsupported, dataType)
	}
	return DataSchema{
		DataType: DataTypeAnnounce,
		Fields: []SchemaField{
			{Name: "ann_id", Type: "string", Required: true},
			{Name: "ann_title", Type: "string", Required: true},
			{Name: "ann_time", Type: "datetime", Required: true},
			{Name: "ann_type", Type: "string", Required: false},
			{Name: "pdf_url", Type: "string", Required: false},
		},
	}, nil
}

// Fetch implements DataSourceAdapter.Fetch.
//
// 失败分诊：
//   - 源不可用 ⇒ `*GovernanceSourceError`（标记 availability=unavailable），不返回空列表成功；
//   - 治理事件字段不合规（缺主数据 / 缺时间 / 缺 ann_id）⇒ 原样返回错误，整批拒绝；
//   - 无关公告 ⇒ 正常跳过（不是治理事件，不算失败）。
func (a *GovernanceAdapter) Fetch(ctx context.Context, req FetchRequest) (*FetchResponse, error) {
	if req.DataType != DataTypeAnnounce {
		return nil, fmt.Errorf("%w: governance: %s", ErrUnsupported, req.DataType)
	}
	if a.source == nil {
		return nil, &GovernanceSourceError{Reason: "no announcement source configured"}
	}
	resp, err := a.source.Fetch(ctx, req)
	if err != nil {
		return nil, &GovernanceSourceError{Reason: err.Error(), Cause: err}
	}
	if resp == nil {
		return nil, &GovernanceSourceError{Reason: "announcement source returned a nil response"}
	}

	items := make([]DataItem, 0, len(resp.Items))
	for i, raw := range resp.Items {
		event, ok, parseErr := ParseGovernanceItem(raw, a.master)
		if parseErr != nil {
			return nil, fmt.Errorf("governance item[%d]: %w", i, parseErr)
		}
		if !ok {
			continue
		}
		items = append(items, event.DataItem())
	}
	return &FetchResponse{
		Source:    a.Name(),
		Items:     items,
		FetchedAt: resp.FetchedAt,
		Latency:   resp.Latency,
		Metadata: map[string]interface{}{
			"governance_available": true,
			"governance_events":    len(items),
		},
	}, nil
}

// HealthCheck implements DataSourceAdapter.HealthCheck.
func (a *GovernanceAdapter) HealthCheck(ctx context.Context) error {
	if a.source == nil {
		return fmt.Errorf("%w: no announcement source configured", ErrGovernanceUnavailable)
	}
	checker, ok := a.source.(interface {
		HealthCheck(context.Context) error
	})
	if !ok {
		return nil
	}
	if err := checker.HealthCheck(ctx); err != nil {
		return &GovernanceSourceError{Reason: err.Error(), Cause: err}
	}
	return nil
}

// RateLimit implements DataSourceAdapter.RateLimit.
func (a *GovernanceAdapter) RateLimit() RateLimitConfig {
	return RateLimitConfig{RequestsPerMinute: 60, Burst: 5}
}

// GovernanceSourceError 是「源不可用」的显式标记。
//
// 它与空结果的区别是调用方分诊的全部依据：`Availability() == "unavailable"`
// 时下游必须 fail-closed（禁止默认放行），而不是把 Items 为空当成「没有事件」。
type GovernanceSourceError struct {
	Reason string
	Cause  error
}

// Error implements error.
func (e *GovernanceSourceError) Error() string {
	return fmt.Sprintf("%s: %s", ErrGovernanceUnavailable, e.Reason)
}

// Unwrap 让 errors.Is(err, ErrGovernanceUnavailable) 成立。
func (e *GovernanceSourceError) Unwrap() error { return ErrGovernanceUnavailable }

// Availability 返回不可用标记（固定为 "unavailable"）。
func (e *GovernanceSourceError) Availability() string { return "unavailable" }

// dataString 读 Data 里的字符串字段（缺失 / 非字符串返回空串）。
func dataString(data map[string]interface{}, key string) string {
	raw, ok := data[key]
	if !ok || raw == nil {
		return ""
	}
	value, ok := raw.(string)
	if !ok {
		return ""
	}
	return strings.TrimSpace(value)
}

// dataTime 读 Data 里的时间字段：time.Time 直接用，字符串按 anchorTimeLayouts 解析。
// 解析不出返回零值，由调用方按「缺时间」拒绝。
func dataTime(data map[string]interface{}, key string) time.Time {
	raw, ok := data[key]
	if !ok || raw == nil {
		return time.Time{}
	}
	switch value := raw.(type) {
	case time.Time:
		if value.IsZero() {
			return time.Time{}
		}
		return value
	case string:
		text := strings.TrimSpace(value)
		if text == "" {
			return time.Time{}
		}
		for _, layout := range anchorTimeLayouts {
			if parsed, err := time.Parse(layout, text); err == nil {
				return parsed
			}
		}
	}
	return time.Time{}
}

// compile-time proof: this connector satisfies the runtime contract.
var _ DataSourceAdapter = (*GovernanceAdapter)(nil)
