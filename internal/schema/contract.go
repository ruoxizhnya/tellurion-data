package schema

// 本文件是 ADR-050 §D2/§D3 的代码化版本：统一数据模型的四个类型
// （`Instrument` / `Contract` / `TermStructure` / `ClauseState`）。
//
// 三条纪律，改之前先读 ADR-050：
//  1. 字段集与 ADR-050 §D2 **逐字段一致**；要改形状先改 ADR，不许代码先行、
//     文档后补（`I-V16.P6` 的门禁）。
//  2. 必填缺失即拒绝构造（各类型的 `Validate`）。可空文本/枚举用空值表示
//     「未登记」，可空数值/日期用指针：落库写 NULL，不许用 0 / 空串近似。
//  3. 同 ID 不同语义一律拒绝迁移（`CheckMigration`），**不做 upsert 覆盖**——
//     模型冲突是数据事故，不是更新。
//
// 映射（ADR-050 §D4）：`Instrument` 扩 `market.stocks` 的列；`Contract` /
// `TermStructure` / `ClauseState` 各自成表；全部 DDL 经 `MarketStatements()`
// 唯一出口聚合，不另立入口。

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
)

// 模型校验的三类拒收信号。调用方用 errors.Is 区分：字段缺失 / 字段非法是
// 数据质量问题（可回源修）；同 ID 不同语义是数据事故（必须人工裁决，不进重试队列）。
var (
	// ErrMissingRequiredField 是必填字段缺失（ADR-050 §D2：必填缺失即拒绝构造）。
	ErrMissingRequiredField = errors.New("schema: required field missing")
	// ErrInvalidFieldValue 是字段取值不在模型允许集合内（词表 / 格式 / 上下界 / 迁移路径）。
	ErrInvalidFieldValue = errors.New("schema: field value not allowed")
	// ErrModelConflict 是同 ID 不同语义（ADR-050 §D3）：拒绝迁移。
	ErrModelConflict = errors.New("schema: model conflict, refusing to migrate")
)

// ─── 词表（ADR-050 §D2 + §5 R3/R4/R5） ─────────────────────────

// AssetClass 是标的类别。本轮先落在 data 仓内部词表，不并入
// `tellurion-contracts` 跨仓枚举（ADR-050 §5 R5：无真实消费方前不升契约）。
type AssetClass string

const (
	AssetClassEquity          AssetClass = "equity"
	AssetClassETF             AssetClass = "etf"
	AssetClassIndex           AssetClass = "index"
	AssetClassOption          AssetClass = "option"
	AssetClassConvertibleBond AssetClass = "convertible_bond"
	AssetClassTreasuryFuture  AssetClass = "treasury_future"
	AssetClassOverseasIndex   AssetClass = "overseas_index"
)

var assetClasses = []AssetClass{
	AssetClassEquity, AssetClassETF, AssetClassIndex, AssetClassOption,
	AssetClassConvertibleBond, AssetClassTreasuryFuture, AssetClassOverseasIndex,
}

// Valid 报告该类别是否在词表内；词表外取值一律拒收（fail-closed）。
func (a AssetClass) Valid() bool {
	for _, v := range assetClasses {
		if a == v {
			return true
		}
	}
	return false
}

// InstrumentStatus 是标的的可交易状态。
type InstrumentStatus string

const (
	InstrumentActive    InstrumentStatus = "active"
	InstrumentSuspended InstrumentStatus = "suspended"
	InstrumentDelisted  InstrumentStatus = "delisted"
)

// Valid 报告状态是否在词表内。
func (s InstrumentStatus) Valid() bool {
	switch s {
	case InstrumentActive, InstrumentSuspended, InstrumentDelisted:
		return true
	default:
		return false
	}
}

// ContractType 是合约类别（期权 / 可转债 / 国债期货）。
type ContractType string

const (
	ContractTypeOption          ContractType = "option"
	ContractTypeConvertibleBond ContractType = "convertible_bond"
	ContractTypeTreasuryFuture  ContractType = "treasury_future"
)

// Valid 报告合约类别是否在词表内。
func (c ContractType) Valid() bool {
	switch c {
	case ContractTypeOption, ContractTypeConvertibleBond, ContractTypeTreasuryFuture:
		return true
	default:
		return false
	}
}

// ValueKind 是期限结构点的取值口径。
type ValueKind string

const (
	ValueKindYield ValueKind = "yield"
	ValueKindPrice ValueKind = "price"
	ValueKindIV    ValueKind = "iv"
)

// Valid 报告取值口径是否在词表内。
func (v ValueKind) Valid() bool {
	switch v {
	case ValueKindYield, ValueKindPrice, ValueKindIV:
		return true
	default:
		return false
	}
}

// ClauseType 是条款类别。
type ClauseType string

const (
	ClauseDownwardRevision ClauseType = "downward_revision"
	ClauseForcedRedemption ClauseType = "forced_redemption"
	ClausePutBack          ClauseType = "put_back"
	ClauseConversion       ClauseType = "conversion"
)

// Valid 报告条款类别是否在词表内。
func (c ClauseType) Valid() bool {
	switch c {
	case ClauseDownwardRevision, ClauseForcedRedemption, ClausePutBack, ClauseConversion:
		return true
	default:
		return false
	}
}

// ClausePhase 是条款状态。ADR-050 §5 R4 把四态扩成五态：多出的 `announced`
// （已公告未触发）正是强赎/下修的「公告日 ≠ 触发日」窗口，缺它就只能把公告
// 当触发，等于把未来信息提前。
type ClausePhase string

const (
	ClausePhaseAnnounced ClausePhase = "announced"
	ClausePhasePending   ClausePhase = "pending"
	ClausePhaseTriggered ClausePhase = "triggered"
	ClausePhaseExercised ClausePhase = "exercised"
	ClausePhaseExpired   ClausePhase = "expired"
)

// Valid 报告状态是否在五态词表内。
func (p ClausePhase) Valid() bool {
	switch p {
	case ClausePhaseAnnounced, ClausePhasePending, ClausePhaseTriggered,
		ClausePhaseExercised, ClausePhaseExpired:
		return true
	default:
		return false
	}
}

// CanTransitionTo 是 ADR-050 §5 R4 的迁移路径校验：
//
//	announced → pending | triggered
//	pending   → triggered
//	triggered → exercised | expired
//
// `exercised` / `expired` 是终态；同态不算迁移（返回 false）。
func (p ClausePhase) CanTransitionTo(next ClausePhase) bool {
	switch p {
	case ClausePhaseAnnounced:
		return next == ClausePhasePending || next == ClausePhaseTriggered
	case ClausePhasePending:
		return next == ClausePhaseTriggered
	case ClausePhaseTriggered:
		return next == ClausePhaseExercised || next == ClausePhaseExpired
	default:
		return false
	}
}

// currencies 是 ADR-050 §D2 允许的结算币种（ISO 4217 子集）。
var currencies = []string{"CNY", "USD", "HKD"}

// tenorVocabulary 是 ADR-050 §5 R3 的固定期限词表；到期型曲线另用
// `expiry:<YYYY-MM-DD>`，禁止自由文本（存储层不做插值，插值只在读面）。
var tenorVocabulary = []string{"1M", "3M", "6M", "1Y", "2Y", "5Y", "10Y", "30Y"}

var tenorExpiryPattern = regexp.MustCompile(`^expiry:(\d{4}-\d{2}-\d{2})$`)

// ValidTenor 报告 tenor 是否合法：固定词表，或可解析的 `expiry:` 到期形式。
func ValidTenor(tenor string) bool {
	for _, v := range tenorVocabulary {
		if tenor == v {
			return true
		}
	}
	m := tenorExpiryPattern.FindStringSubmatch(tenor)
	if m == nil {
		return false
	}
	_, err := time.Parse("2006-01-02", m[1])
	return err == nil
}

// ─── 四类型（ADR-050 §D2） ─────────────────────────────────────

// Instrument 是标的：基础身份与可交易窗口。落点是 `market.stocks` 扩列
// （`instrument_id` 与 `symbol` 一一映射，不新建第二张标的主表）。
type Instrument struct {
	// InstrumentID 是稳定身份（建议 `exchange:symbol`）。
	InstrumentID string
	Symbol       string
	Name         string
	// Exchange 是 SSE / SZSE / BSE / 境外交易所代码。
	Exchange   string
	AssetClass AssetClass
	Currency   string
	Status     InstrumentStatus
	// 以下可空：空值 / nil 表示「未登记」，落库写 NULL。
	Board      string
	Industry   string
	LotSize    *int
	ListDate   *time.Time
	DelistDate *time.Time
}

// Validate 校验 Instrument 的必填字段与取值集合。
func (i Instrument) Validate() error {
	var errs []error
	for _, f := range []struct{ name, value string }{
		{"instrument_id", i.InstrumentID},
		{"symbol", i.Symbol},
		{"name", i.Name},
		{"exchange", i.Exchange},
	} {
		if err := requireField("instrument", f.name, f.value); err != nil {
			errs = append(errs, err)
		}
	}
	if err := requireEnumOf("instrument", "asset_class", string(i.AssetClass), func(s string) bool {
		return AssetClass(s).Valid()
	}); err != nil {
		errs = append(errs, err)
	}
	if err := requireCurrency("instrument", i.Currency); err != nil {
		errs = append(errs, err)
	}
	if err := requireEnumOf("instrument", "status", string(i.Status), func(s string) bool {
		return InstrumentStatus(s).Valid()
	}); err != nil {
		errs = append(errs, err)
	}
	if i.LotSize != nil && *i.LotSize <= 0 {
		errs = append(errs, fmt.Errorf("%w: instrument.lot_size = %d, must be > 0", ErrInvalidFieldValue, *i.LotSize))
	}
	if i.ListDate != nil && i.DelistDate != nil && i.DelistDate.Before(*i.ListDate) {
		errs = append(errs, fmt.Errorf("%w: instrument.delist_date precedes list_date", ErrInvalidFieldValue))
	}
	return errors.Join(errs...)
}

// Contract 是从标的派生的、有到期与乘数的可交易对象，落 `market.contracts`。
type Contract struct {
	// ContractID 按 ADR-050 §5 R2 必带交易所前缀，格式 `<exchange>:<symbol>`，全局唯一。
	ContractID   string
	InstrumentID string
	ContractType ContractType
	// Multiplier 是合约乘数，必须 > 0。
	Multiplier float64
	Currency   string
	// MaturityDate 是到期日（必填）。
	MaturityDate time.Time
	// 以下可空：nil / 空值表示「未登记」。
	Strike        *float64
	ExerciseStyle string // european | american（仅期权）
	Settlement    string // physical | cash
	IssueDate     *time.Time
	LastTradeDate *time.Time
	TermsVersion  *int
}

// Validate 校验 Contract 的必填字段、格式与期权专属约束。
func (c Contract) Validate() error {
	var errs []error
	if err := requireField("contract", "contract_id", c.ContractID); err != nil {
		errs = append(errs, err)
	} else if !validContractID(c.ContractID) {
		errs = append(errs, fmt.Errorf("%w: contract.contract_id = %q, want <exchange>:<symbol>",
			ErrInvalidFieldValue, c.ContractID))
	}
	if err := requireField("contract", "instrument_id", c.InstrumentID); err != nil {
		errs = append(errs, err)
	}
	if err := requireEnumOf("contract", "contract_type", string(c.ContractType), func(s string) bool {
		return ContractType(s).Valid()
	}); err != nil {
		errs = append(errs, err)
	}
	if c.Multiplier <= 0 {
		errs = append(errs, fmt.Errorf("%w: contract.multiplier = %v, must be > 0", ErrInvalidFieldValue, c.Multiplier))
	}
	if err := requireCurrency("contract", c.Currency); err != nil {
		errs = append(errs, err)
	}
	if c.MaturityDate.IsZero() {
		errs = append(errs, fmt.Errorf("%w: contract.maturity_date", ErrMissingRequiredField))
	}
	if c.ExerciseStyle != "" {
		if c.ExerciseStyle != "european" && c.ExerciseStyle != "american" {
			errs = append(errs, fmt.Errorf("%w: contract.exercise_style = %q, allowed european/american",
				ErrInvalidFieldValue, c.ExerciseStyle))
		}
		if c.ContractType != ContractTypeOption {
			errs = append(errs, fmt.Errorf("%w: contract.exercise_style is option-only, contract_type = %q",
				ErrInvalidFieldValue, c.ContractType))
		}
	}
	if c.Strike != nil && c.ContractType != ContractTypeOption {
		errs = append(errs, fmt.Errorf("%w: contract.strike is option-only, contract_type = %q",
			ErrInvalidFieldValue, c.ContractType))
	}
	if c.Settlement != "" && c.Settlement != "physical" && c.Settlement != "cash" {
		errs = append(errs, fmt.Errorf("%w: contract.settlement = %q, allowed physical/cash",
			ErrInvalidFieldValue, c.Settlement))
	}
	if c.TermsVersion != nil && *c.TermsVersion <= 0 {
		errs = append(errs, fmt.Errorf("%w: contract.terms_version = %d, must be > 0",
			ErrInvalidFieldValue, *c.TermsVersion))
	}
	if c.IssueDate != nil && c.LastTradeDate != nil && c.LastTradeDate.Before(*c.IssueDate) {
		errs = append(errs, fmt.Errorf("%w: contract.last_trade_date precedes issue_date", ErrInvalidFieldValue))
	}
	if c.LastTradeDate != nil && !c.MaturityDate.IsZero() && c.LastTradeDate.After(c.MaturityDate) {
		errs = append(errs, fmt.Errorf("%w: contract.last_trade_date is after maturity_date", ErrInvalidFieldValue))
	}
	return errors.Join(errs...)
}

// TermStructure 是某一时点上「期限 → 值」的曲线点，落
// `market.term_structure_points`；身份含 `source`，跨源差异不做后者覆盖前者。
type TermStructure struct {
	CurveID      string
	InstrumentID string
	// AsOf 是观测时点（PIT 锚点）。
	AsOf  time.Time
	Tenor string
	// Value 必填：用指针区分「未登记」与合法的 0 值。
	Value     *float64
	ValueKind ValueKind
	Source    string
}

// Validate 校验 TermStructure 的必填字段与 tenor 词表。
func (t TermStructure) Validate() error {
	var errs []error
	for _, f := range []struct{ name, value string }{
		{"curve_id", t.CurveID},
		{"instrument_id", t.InstrumentID},
		{"tenor", t.Tenor},
		{"source", t.Source},
	} {
		if err := requireField("term_structure", f.name, f.value); err != nil {
			errs = append(errs, err)
		}
	}
	if t.AsOf.IsZero() {
		errs = append(errs, fmt.Errorf("%w: term_structure.as_of", ErrMissingRequiredField))
	}
	if t.Tenor != "" && !ValidTenor(t.Tenor) {
		errs = append(errs, fmt.Errorf("%w: term_structure.tenor = %q, want %s or expiry:<YYYY-MM-DD>",
			ErrInvalidFieldValue, t.Tenor, strings.Join(tenorVocabulary, "/")))
	}
	if t.Value == nil {
		errs = append(errs, fmt.Errorf("%w: term_structure.value", ErrMissingRequiredField))
	}
	if err := requireEnumOf("term_structure", "value_kind", string(t.ValueKind), func(s string) bool {
		return ValueKind(s).Valid()
	}); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// ClauseState 是条款状态机的一条记录，落 `market.clause_states`。
type ClauseState struct {
	ContractID string
	ClauseType ClauseType
	// State 是五态之一（ADR-050 §5 R4）。
	State ClausePhase
	// AsOf 是状态生效时点（PIT 锚点）；同一 (contract, clause, as_of) 不得改写。
	AsOf time.Time
	// Version 是同一条款的修订版本（递增，不覆盖历史）。
	Version int
	// 以下可空：空值表示「未登记」。
	TriggerRuleID string
	EvidenceRef   string
}

// Validate 校验 ClauseState 的必填字段、状态词表与证据要求。
//
// `triggered` 及之后必须带 `evidence_ref`（ADR-050 §D2：没有证据的状态变更
// 拒绝入库，「静态字段近似」正是本条要消灭的形态）。
func (c ClauseState) Validate() error {
	var errs []error
	if err := requireField("clause_state", "contract_id", c.ContractID); err != nil {
		errs = append(errs, err)
	}
	if err := requireEnumOf("clause_state", "clause_type", string(c.ClauseType), func(s string) bool {
		return ClauseType(s).Valid()
	}); err != nil {
		errs = append(errs, err)
	}
	if err := requireEnumOf("clause_state", "state", string(c.State), func(s string) bool {
		return ClausePhase(s).Valid()
	}); err != nil {
		errs = append(errs, err)
	}
	if c.AsOf.IsZero() {
		errs = append(errs, fmt.Errorf("%w: clause_state.as_of", ErrMissingRequiredField))
	}
	if c.Version <= 0 {
		errs = append(errs, fmt.Errorf("%w: clause_state.version = %d, must be > 0", ErrInvalidFieldValue, c.Version))
	}
	switch c.State {
	case ClausePhaseTriggered, ClausePhaseExercised, ClausePhaseExpired:
		if strings.TrimSpace(c.EvidenceRef) == "" {
			errs = append(errs, fmt.Errorf("%w: clause_state.evidence_ref is required when state = %q",
				ErrMissingRequiredField, c.State))
		}
	}
	return errors.Join(errs...)
}

// ─── 迁移：批量校验 + 冲突判定（ADR-050 §D3） ────────────────────

// ContractModel 是一次迁移提交的模型行集合。
type ContractModel struct {
	Instruments    []Instrument
	Contracts      []Contract
	TermStructures []TermStructure
	ClauseStates   []ClauseState
}

// Validate 校验每一行的必填/取值，并检出**同批次内**的同 ID 不同语义。
func (m ContractModel) Validate() error {
	var errs []error
	for i, v := range m.Instruments {
		if err := v.Validate(); err != nil {
			errs = append(errs, fmt.Errorf("instruments[%d]: %w", i, err))
		}
	}
	for i, v := range m.Contracts {
		if err := v.Validate(); err != nil {
			errs = append(errs, fmt.Errorf("contracts[%d]: %w", i, err))
		}
	}
	for i, v := range m.TermStructures {
		if err := v.Validate(); err != nil {
			errs = append(errs, fmt.Errorf("term_structures[%d]: %w", i, err))
		}
	}
	for i, v := range m.ClauseStates {
		if err := v.Validate(); err != nil {
			errs = append(errs, fmt.Errorf("clause_states[%d]: %w", i, err))
		}
	}
	errs = append(errs, m.intraBatchConflicts()...)
	return errors.Join(errs...)
}

// intraBatchConflicts 检出同一批里同 ID 却不同语义的行（重放同一批允许，
// 同一批自相矛盾不允许）。
func (m ContractModel) intraBatchConflicts() []error {
	var errs []error

	seenInstrument := map[string]Instrument{}
	for _, v := range m.Instruments {
		if old, ok := seenInstrument[v.InstrumentID]; ok {
			if err := instrumentConflict(old, v); err != nil {
				errs = append(errs, err)
			}
			continue
		}
		seenInstrument[v.InstrumentID] = v
	}

	seenContract := map[string]Contract{}
	for _, v := range m.Contracts {
		if old, ok := seenContract[v.ContractID]; ok {
			if err := contractConflict(old, v); err != nil {
				errs = append(errs, err)
			}
			continue
		}
		seenContract[v.ContractID] = v
	}

	seenTerm := map[string]TermStructure{}
	for _, v := range m.TermStructures {
		key := termIdentity(v)
		if old, ok := seenTerm[key]; ok {
			if err := termConflict(old, v); err != nil {
				errs = append(errs, err)
			}
			continue
		}
		seenTerm[key] = v
	}

	seenClauseAt := map[string]ClauseState{}
	for _, v := range m.ClauseStates {
		key := clauseAsOfIdentity(v)
		if old, ok := seenClauseAt[key]; ok {
			if err := clauseAsOfConflict(old, v); err != nil {
				errs = append(errs, err)
			}
			continue
		}
		seenClauseAt[key] = v
	}

	return errs
}

// CheckMigration 是迁移闸门：`incoming` 与 `existing` 无冲突时返回 nil，
// 有冲突时返回 wrap `ErrModelConflict` 的错误。
//
// 它**不写库、不做 upsert**：无冲突只代表可以写入，既有行保持不变；
// 冲突则原样保留既有行并报错（ADR-050 §D3）。
func CheckMigration(existing, incoming ContractModel) error {
	if err := incoming.Validate(); err != nil {
		return err
	}

	var errs []error

	byInstrument := make(map[string]Instrument, len(existing.Instruments))
	for _, v := range existing.Instruments {
		byInstrument[v.InstrumentID] = v
	}
	for _, v := range incoming.Instruments {
		if old, ok := byInstrument[v.InstrumentID]; ok {
			if err := instrumentConflict(old, v); err != nil {
				errs = append(errs, err)
			}
		}
	}

	byContract := make(map[string]Contract, len(existing.Contracts))
	for _, v := range existing.Contracts {
		byContract[v.ContractID] = v
	}
	for _, v := range incoming.Contracts {
		if old, ok := byContract[v.ContractID]; ok {
			if err := contractConflict(old, v); err != nil {
				errs = append(errs, err)
			}
		}
	}

	byTerm := make(map[string]TermStructure, len(existing.TermStructures))
	for _, v := range existing.TermStructures {
		byTerm[termIdentity(v)] = v
	}
	for _, v := range incoming.TermStructures {
		if old, ok := byTerm[termIdentity(v)]; ok {
			if err := termConflict(old, v); err != nil {
				errs = append(errs, err)
			}
		}
	}

	errs = append(errs, checkClauseMigration(existing.ClauseStates, incoming.ClauseStates)...)
	return errors.Join(errs...)
}

// checkClauseMigration 落实 ADR-050 §D3 第三条与 §5 R4 的迁移路径：
//   - 同 `(contract_id, clause_type, as_of)` 但 `state` 不同 ⇒ 冲突（修订必须递增 version）；
//   - 同 `(contract_id, clause_type, version)` 但内容不同 ⇒ 冲突（主键同一行不能改义）；
//   - 版本递增时状态必须沿五态迁移路径推进。
func checkClauseMigration(existing, incoming []ClauseState) []error {
	var errs []error

	byAsOf := make(map[string]ClauseState, len(existing))
	byPK := make(map[string]ClauseState, len(existing))
	latest := make(map[string]ClauseState, len(existing))
	for _, v := range existing {
		byAsOf[clauseAsOfIdentity(v)] = v
		byPK[clausePKIdentity(v)] = v
		key := clauseSeriesIdentity(v)
		if old, ok := latest[key]; !ok || v.Version > old.Version {
			latest[key] = v
		}
	}

	for _, v := range incoming {
		if old, ok := byPK[clausePKIdentity(v)]; ok {
			if !sameClauseRow(old, v) {
				errs = append(errs, fmt.Errorf("%w: clause_state %s %s version %d already exists with different content",
					ErrModelConflict, v.ContractID, v.ClauseType, v.Version))
			}
			continue // 重放同一行：幂等
		}
		if old, ok := byAsOf[clauseAsOfIdentity(v)]; ok && old.State != v.State {
			errs = append(errs, clauseAsOfConflict(old, v))
		}
	}

	// 迁移路径：按 (contract_id, clause_type) 分组，从既有最新版本起逐版校验。
	grouped := map[string][]ClauseState{}
	var order []string
	for _, v := range incoming {
		key := clauseSeriesIdentity(v)
		if _, ok := grouped[key]; !ok {
			order = append(order, key)
		}
		grouped[key] = append(grouped[key], v)
	}
	sort.Strings(order)
	for _, key := range order {
		rows := grouped[key]
		sort.Slice(rows, func(i, j int) bool { return rows[i].Version < rows[j].Version })

		prev, hasPrev := latest[key]
		for _, row := range rows {
			if hasPrev && row.Version <= prev.Version {
				continue // 已被主键/时点冲突分支覆盖
			}
			if hasPrev && !prev.State.CanTransitionTo(row.State) {
				errs = append(errs, fmt.Errorf("%w: clause_state %s %s: %q -> %q is not an allowed transition",
					ErrInvalidFieldValue, row.ContractID, row.ClauseType, prev.State, row.State))
			}
			prev, hasPrev = row, true
		}
	}

	return errs
}

func instrumentConflict(old, in Instrument) error {
	if old.AssetClass != in.AssetClass {
		return fmt.Errorf("%w: instrument %s asset_class %q -> %q",
			ErrModelConflict, in.InstrumentID, old.AssetClass, in.AssetClass)
	}
	if old.Currency != in.Currency {
		return fmt.Errorf("%w: instrument %s currency %q -> %q",
			ErrModelConflict, in.InstrumentID, old.Currency, in.Currency)
	}
	if old.Exchange != in.Exchange {
		return fmt.Errorf("%w: instrument %s exchange %q -> %q",
			ErrModelConflict, in.InstrumentID, old.Exchange, in.Exchange)
	}
	return nil
}

func contractConflict(old, in Contract) error {
	if old.ContractType != in.ContractType {
		return fmt.Errorf("%w: contract %s contract_type %q -> %q",
			ErrModelConflict, in.ContractID, old.ContractType, in.ContractType)
	}
	if old.Multiplier != in.Multiplier {
		return fmt.Errorf("%w: contract %s multiplier %v -> %v",
			ErrModelConflict, in.ContractID, old.Multiplier, in.Multiplier)
	}
	if !old.MaturityDate.Equal(in.MaturityDate) {
		return fmt.Errorf("%w: contract %s maturity_date %s -> %s",
			ErrModelConflict, in.ContractID,
			old.MaturityDate.UTC().Format(time.RFC3339), in.MaturityDate.UTC().Format(time.RFC3339))
	}
	return nil
}

func termConflict(old, in TermStructure) error {
	if old.Value == nil || in.Value == nil {
		return nil // 必填校验已单独报错，这里不做二次判定
	}
	if old.ValueKind != in.ValueKind || *old.Value != *in.Value {
		return fmt.Errorf("%w: term_structure %s %s as_of %s tenor %s source %s: %v %v -> %v %v",
			ErrModelConflict, in.CurveID, in.InstrumentID, in.AsOf.UTC().Format(time.RFC3339),
			in.Tenor, in.Source, old.ValueKind, *old.Value, in.ValueKind, *in.Value)
	}
	return nil
}

func clauseAsOfConflict(old, in ClauseState) error {
	if old.State == in.State {
		return nil
	}
	return fmt.Errorf("%w: clause_state %s %s as_of %s: state %q -> %q",
		ErrModelConflict, in.ContractID, in.ClauseType, in.AsOf.UTC().Format(time.RFC3339), old.State, in.State)
}

func sameClauseRow(a, b ClauseState) bool {
	return a.ContractID == b.ContractID && a.ClauseType == b.ClauseType &&
		a.Version == b.Version && a.State == b.State && a.AsOf.Equal(b.AsOf) &&
		a.TriggerRuleID == b.TriggerRuleID && a.EvidenceRef == b.EvidenceRef
}

// 身份键统一走 UTC 瞬时，避免同一时刻的不同 Location 拼出两个键。

func termIdentity(t TermStructure) string {
	return strings.Join([]string{
		t.CurveID, t.InstrumentID, t.AsOf.UTC().Format(time.RFC3339Nano), t.Tenor, t.Source,
	}, "|")
}

func clauseAsOfIdentity(c ClauseState) string {
	return strings.Join([]string{
		c.ContractID, string(c.ClauseType), c.AsOf.UTC().Format(time.RFC3339Nano),
	}, "|")
}

func clausePKIdentity(c ClauseState) string {
	return fmt.Sprintf("%s|%s|%d", c.ContractID, c.ClauseType, c.Version)
}

func clauseSeriesIdentity(c ClauseState) string {
	return c.ContractID + "|" + string(c.ClauseType)
}

// ─── 校验小工具 ─────────────────────────────────────────────

func requireField(typ, field, value string) error {
	if strings.TrimSpace(value) == "" {
		return fmt.Errorf("%w: %s.%s", ErrMissingRequiredField, typ, field)
	}
	return nil
}

func requireEnumOf(typ, field, value string, valid func(string) bool) error {
	if err := requireField(typ, field, value); err != nil {
		return err
	}
	if !valid(value) {
		return fmt.Errorf("%w: %s.%s = %q", ErrInvalidFieldValue, typ, field, value)
	}
	return nil
}

func requireCurrency(typ, value string) error {
	return requireEnumOf(typ, "currency", value, func(s string) bool {
		for _, c := range currencies {
			if s == c {
				return true
			}
		}
		return false
	})
}

// validContractID 校验 ADR-050 §5 R2 的 `<exchange>:<symbol>` 形状（全局唯一）。
func validContractID(id string) bool {
	parts := strings.Split(id, ":")
	return len(parts) == 2 && strings.TrimSpace(parts[0]) != "" && strings.TrimSpace(parts[1]) != ""
}

// ─── DDL（ADR-050 §D4；经 MarketStatements() 聚合） ─────────────

// contractStatements 返回四类型对应的建表/加列语句（有序、幂等）。
//
// 它**不是**第二个 DDL 入口：`MarketStatements()` 把它聚合进去，调用方仍然
// 只认那一个出口。`Instrument` 走 `market.stocks` 扩列（不新建第二张标的
// 主表）；其余三类型各自成表（禁止平铺进 `market.ohlcv_*`）。
func contractStatements() []string {
	return []string{
		// Instrument → market.stocks 扩列（沿用 delist_date 的幂等加列先例）。
		`ALTER TABLE IF EXISTS market.stocks ADD COLUMN IF NOT EXISTS asset_class VARCHAR(32)`,
		`ALTER TABLE IF EXISTS market.stocks ADD COLUMN IF NOT EXISTS currency VARCHAR(3)`,
		`ALTER TABLE IF EXISTS market.stocks ADD COLUMN IF NOT EXISTS board VARCHAR(16)`,
		`ALTER TABLE IF EXISTS market.stocks ADD COLUMN IF NOT EXISTS lot_size INT`,

		// Contract → market.contracts（instrument_id 是外键语义，不建 FK 约束，写侧校验）。
		`CREATE TABLE IF NOT EXISTS market.contracts (
			contract_id     VARCHAR(64) PRIMARY KEY,
			instrument_id   VARCHAR(64) NOT NULL,
			contract_type   VARCHAR(32) NOT NULL,
			multiplier      DOUBLE PRECISION NOT NULL,
			currency        VARCHAR(3) NOT NULL,
			maturity_date   DATE NOT NULL,
			strike          DOUBLE PRECISION,
			exercise_style  VARCHAR(16),
			settlement      VARCHAR(16),
			issue_date      DATE,
			last_trade_date DATE,
			terms_version   INT,
			created_at      TIMESTAMPTZ DEFAULT NOW(),
			CONSTRAINT ck_contracts_type CHECK (contract_type IN ('option', 'convertible_bond', 'treasury_future')),
			CONSTRAINT ck_contracts_multiplier CHECK (multiplier > 0)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_contracts_instrument ON market.contracts (instrument_id)`,
		`CREATE INDEX IF NOT EXISTS idx_contracts_maturity ON market.contracts (maturity_date)`,

		// TermStructure → market.term_structure_points（source 参与身份）。
		// 是否建 hypertable 由 ADR-047 判据决定，本条不裁。
		`CREATE TABLE IF NOT EXISTS market.term_structure_points (
			curve_id      VARCHAR(64) NOT NULL,
			instrument_id VARCHAR(64) NOT NULL,
			as_of         TIMESTAMPTZ NOT NULL,
			tenor         VARCHAR(32) NOT NULL,
			source        VARCHAR(32) NOT NULL,
			value_kind    VARCHAR(16) NOT NULL,
			value         DOUBLE PRECISION NOT NULL,
			PRIMARY KEY (curve_id, instrument_id, as_of, tenor, source),
			CONSTRAINT ck_term_structure_value_kind CHECK (value_kind IN ('yield', 'price', 'iv'))
		)`,

		// ClauseState → market.clause_states（主键含 version，as_of 建索引）。
		`CREATE TABLE IF NOT EXISTS market.clause_states (
			contract_id     VARCHAR(64) NOT NULL,
			clause_type     VARCHAR(32) NOT NULL,
			version         INT NOT NULL,
			state           VARCHAR(16) NOT NULL,
			as_of           TIMESTAMPTZ NOT NULL,
			trigger_rule_id VARCHAR(64),
			evidence_ref    VARCHAR(64),
			PRIMARY KEY (contract_id, clause_type, version),
			CONSTRAINT ck_clause_states_state CHECK (state IN ('announced', 'pending', 'triggered', 'exercised', 'expired'))
		)`,
		`CREATE INDEX IF NOT EXISTS idx_clause_states_as_of ON market.clause_states (as_of)`,
	}
}
