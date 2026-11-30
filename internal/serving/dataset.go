package serving

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/ruoxizhnya/tellurion-contracts/domain/market"
	contracts "github.com/ruoxizhnya/tellurion-contracts/engine"

	"tellurion-data/internal/lake"
)

// knownAdjustments 是 resolve 允许的复权口径词表。
//
// 口径由**请求方（core）给**，本仓不猜、也不读 core 的
// `backtest_adjustment_anchors`（该表 owner = core 回测域；本仓去读就是
// 跨 owner 摸表 + hash 口径两处各算一遍）。
var knownAdjustments = []string{"qfq", "hfq", "none"}

// ResolveRequest 是 `GET /datasets/resolve` 的参数集合。
type ResolveRequest struct {
	// Universe / IndexCode / Symbols 三选一（口径二义即 400，不静默挑优先级）。
	Universe  string
	IndexCode string
	Symbols   []string

	From time.Time
	To   time.Time
	// Frequency 是目标频率；源频率由 aggregator 推导（15m ← 1m）。
	Frequency market.Frequency
	// Adjustment 是复权口径（qfq / hfq / none）。必填：空串不是「none」。
	Adjustment string
	// AsOf 是物化上界：任何返回记录的 visible_at 必须 <= AsOf。
	AsOf time.Time
}

// Validate 校验参数，fail-closed。
func (r ResolveRequest) Validate() error {
	if r.From.IsZero() {
		return fmt.Errorf("%w: from", ErrMissingParameter)
	}
	if r.To.IsZero() {
		return fmt.Errorf("%w: to", ErrMissingParameter)
	}
	if r.To.Before(r.From) {
		return fmt.Errorf("%w: to is before from", ErrInvalidParameter)
	}
	if !r.Frequency.Valid() {
		return fmt.Errorf("%w: freq %q is not a known frequency (known: 1m/15m/1d)", ErrInvalidParameter, r.Frequency.String())
	}
	if r.AsOf.IsZero() {
		return fmt.Errorf("%w: as_of", ErrMissingParameter)
	}
	adj := strings.TrimSpace(r.Adjustment)
	if adj == "" {
		return fmt.Errorf("%w: adjustment", ErrMissingParameter)
	}
	if !isKnownAdjustment(adj) {
		return fmt.Errorf("%w: adjustment %q is not one of qfq/hfq/none", ErrInvalidParameter, adj)
	}

	name := strings.TrimSpace(r.Universe)
	indexCode := strings.TrimSpace(r.IndexCode)
	switch {
	case name != "" && indexCode != "":
		return fmt.Errorf("%w: universe and index_code are both set", ErrUniverseAmbiguous)
	case (name != "" || indexCode != "") && len(r.Symbols) > 0:
		return fmt.Errorf("%w: symbols cannot be combined with universe/index_code", ErrUniverseAmbiguous)
	case name == "" && indexCode == "" && len(r.Symbols) == 0:
		return fmt.Errorf("%w: universe (or index_code / symbols)", ErrMissingParameter)
	}
	for _, s := range r.Symbols {
		if strings.TrimSpace(s) == "" {
			return fmt.Errorf("%w: symbol list contains an empty entry", ErrInvalidParameter)
		}
	}
	return nil
}

// adjustment 返回规范化后的复权口径。
func (r ResolveRequest) adjustment() string { return strings.TrimSpace(r.Adjustment) }

// Metadata 是 resolve 的六分量回显（`tellurion-data:docs/api-schema.md` §1）。
//
// 六分量 = universe_hash / window / frequency / data_version / calendar_hash /
// adjustment_basis（QT-03 唯一定义）。`AsOf` 与 `Universe` 是**回显**而不是
// hash 分量：
//   - `Universe` 进 hash 的是折好的 `universe_hash`，此处回显原始集合供人读；
//   - `AsOf` 决定可见上界，却**不在冻结六分量里** ⇒ 同六分量、不同 `as_of`
//     会撞同一个 hash。本仓的处置是 fail-closed：缓存命中同 hash 但 metadata
//     不同即报 `ErrSnapshotMismatch`，绝不静默返回别人的数据集。
//     这是一个已登记的风险项（docs/ARCHITECTURE.md §8 注），裁决属 QT-03 后继。
type Metadata struct {
	Universe        []string  `json:"universe"`
	UniverseHash    string    `json:"universe_hash"`
	WindowStart     time.Time `json:"window_start"`
	WindowEnd       time.Time `json:"window_end"`
	Frequency       string    `json:"frequency"`
	DataVersion     string    `json:"data_version"`
	CalendarHash    string    `json:"calendar_hash"`
	AdjustmentBasis string    `json:"adjustment_basis"`
	AsOf            time.Time `json:"as_of"`
}

// snapshotInput 把 metadata 折成 contracts 的 hash 输入。
//
// 这是**唯一**允许产出 `dataset_snapshot_hash` 的路径：本包不自己实现
// canonical 编码（唯一定义处 = contracts/engine/provenance.go）。
func (m Metadata) snapshotInput(calendar []time.Time) contracts.DatasetSnapshotInput {
	return contracts.DatasetSnapshotInput{
		Universe:        m.Universe,
		Window:          contracts.DateRange{Start: m.WindowStart, End: m.WindowEnd},
		Frequency:       m.Frequency,
		DataVersion:     m.DataVersion,
		Calendar:        calendar,
		AdjustmentBasis: m.AdjustmentBasis,
	}
}

// validateEcho 校验回显字段与它们的**同源定义**一致。
//
// `UniverseHash` / `CalendarHash` 是回显，不进 snapshotInput（Hash() 会自己
// 重算）。回显与定义分离就有漂移的空间：改 `Universe` 忘了改回显，响应里的
// 两个 hash 会指向不同东西。这里 fail-closed 拦掉，不给「看起来对」的响应。
func (m Metadata) validateEcho(calendar []time.Time) error {
	if got := contracts.UniverseHash(m.Universe); got != m.UniverseHash {
		return fmt.Errorf("%w: universe_hash echo %s does not match universe %v (%s)",
			ErrSnapshotMismatch, m.UniverseHash, m.Universe, got)
	}
	if got := contracts.CalendarHash(calendar); got != m.CalendarHash {
		return fmt.Errorf("%w: calendar_hash echo %s does not match the calendar (%s)",
			ErrSnapshotMismatch, m.CalendarHash, got)
	}
	return nil
}

// ResolveResult 是 resolve 的返回：hash + 六分量回显 + 票池的 PIT 可判定标记。
//
// `PITEligible` 只在 resolve 响应里给，不进 `Metadata`：它由票池来源决定，而
// 六分量 hash 不含它——同一批 symbols 既可能来自显式入参（PIT 可还原），也可能
// 来自指数成分快照（不可还原）。若把它塞进 Metadata，同 hash 两种来源会在缓存
// 里撞出 `ErrSnapshotMismatch`；放在顶层则是「这一次解析的来源」，与快照内容
// 的正交事实。
type ResolveResult struct {
	Hash        string   `json:"dataset_hash"`
	Metadata    Metadata `json:"metadata"`
	PITEligible bool     `json:"pit_eligible"`
	// Identity 是本次快照的统一身份（`I-V04.P4` + `I-V21.P1`）。
	//
	// 只在身份成立时出现：`data_version` 未登记 ⇒ 身份缺失
	// （`ErrIdentityMissing`），resolve 仍按既有裁决回 200 + 空 `data_version`，
	// 但**不携带**身份——那种快照禁止转正。
	//
	// 后续扩展点：D-06 的转正记录从这里取源快照 hash 与分量；D-08 会把它下沉到
	// `Dataset`（`cacheEntry` 持有 calendar 与 bars，可免二次派生）。
	Identity *DatasetIdentity `json:"identity,omitempty"`
}

// identityOrAbsent 由**已校验**的 metadata 派生身份，供装配层直接使用。
//
// 「身份缺失」（未登记 data_version）返回 nil + nil：那是既有裁决允许的
// 「未登记」状态，不是失败；其余错误（回显漂移、日历不可用）照常上抛，
// 不许在这里吞掉。
func identityOrAbsent(meta Metadata, calendar []time.Time, sampling IdentitySampling) (*DatasetIdentity, error) {
	identity, err := meta.Identity(calendar, sampling)
	switch {
	case err == nil:
		return &identity, nil
	case errors.Is(err, ErrIdentityMissing):
		return nil, nil
	default:
		return nil, err
	}
}

// Dataset 是按 hash 取回的数据集（run 前一次物化）。
//
// `Bars` 的形状是 `map[string][]OHLCV`：窗口内缺数据的 symbol **直接缺席**，
// 不补零值（同 `DataEngine.Snapshot` 的既有语义）。
//
// 形状定稿（D-06，2026-12-01）：本类型**不预置**没有产出方的字段——
// 转正记录（`PromotionRecord`）走 `Promoter` 与账本（见下），身份
// （`DatasetIdentity`）走 `ResolveResult.Identity`。D-08 补上快照回退的
// 两个标记（`Fallback` / `FallbackFrom`）；「冻结」不设字段——它是
// `ErrSnapshotFrozen` 这条错误，不是一种数据集状态，返回的是零值 Dataset。
type Dataset struct {
	Hash     string                    `json:"hash"`
	Metadata Metadata                  `json:"metadata"`
	Bars     map[string][]market.OHLCV `json:"bars"`
	// Digest 是 Bars 的确定性序列化指纹（sha256 hex），用于「同 hash 两次
	// 拉取字节一致」的自证与缓存内容校验。
	Digest string `json:"digest"`
	// Fallback 表示本次返回的是**上一快照**：请求的 hash 自证失败，服务了同口径
	// 的上一份可用快照（`I-V21.P5`）。下游据此标注「降级快照」，不许当成原快照。
	Fallback bool `json:"fallback"`
	// FallbackFrom 是被回退掉的请求 hash（正常取回时为空）。
	FallbackFrom string `json:"fallback_from,omitempty"`
}

// encodeBars 产出确定性字节（map 键序由 encoding/json 保证升序）与指纹。
func encodeBars(bars map[string][]market.OHLCV) ([]byte, string, error) {
	payload, err := json.Marshal(bars)
	if err != nil {
		return nil, "", fmt.Errorf("serving: encode bars: %w", err)
	}
	sum := sha256.Sum256(payload)
	return payload, hex.EncodeToString(sum[:]), nil
}

// cloneBars 深拷贝，防调用方改动缓存内容。
func cloneBars(bars map[string][]market.OHLCV) map[string][]market.OHLCV {
	if bars == nil {
		return nil
	}
	out := make(map[string][]market.OHLCV, len(bars))
	for symbol, series := range bars {
		if series == nil {
			out[symbol] = nil
			continue
		}
		cp := make([]market.OHLCV, len(series))
		copy(cp, series)
		out[symbol] = cp
	}
	return out
}

// normalizeSymbols 去空、去重、排序。空 symbol 是参数错误，不静默丢。
func normalizeSymbols(in []string) ([]string, error) {
	out := make([]string, 0, len(in))
	seen := make(map[string]struct{}, len(in))
	for _, raw := range in {
		s := strings.TrimSpace(raw)
		if s == "" {
			return nil, fmt.Errorf("%w: symbol list contains an empty entry", ErrInvalidParameter)
		}
		if _, dup := seen[s]; dup {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	sort.Strings(out)
	return out, nil
}

func isKnownAdjustment(adj string) bool {
	for _, k := range knownAdjustments {
		if adj == k {
			return true
		}
	}
	return false
}

// sortDays 校验交易日轴严格递增（保序是 calendar_hash 的语义前提）。
func validateCalendar(days []time.Time) error {
	if len(days) == 0 {
		return ErrEmptyCalendar
	}
	for i := 1; i < len(days); i++ {
		if !days[i].After(days[i-1]) {
			return fmt.Errorf("%w: calendar is not strictly increasing at index %d", ErrInvalidParameter, i)
		}
		if days[i].IsZero() {
			return fmt.Errorf("%w: calendar contains a zero date at index %d", ErrInvalidParameter, i)
		}
	}
	if days[0].IsZero() {
		return fmt.Errorf("%w: calendar contains a zero date at index 0", ErrInvalidParameter)
	}
	return nil
}

// ─── 转正路径（`I-V21.P3`）────────────────────────────────────────
//
// 转正 = 把**研发态**的一份快照落到**生产**目标分区。三条硬口径：
//   - 方向单向：只允许研发 → 生产；生产反写研发是显式错误（`ErrPromotionDirection`），
//     不是「悄悄忽略」；
//   - 有账可查：成功与失败都落 `PromotionRecord`（源 hash、目标分区、时间、操作者、结果），
//     失败还要写明是否回滚成功；
//   - 失败回滚：目标分区回到转正前的状态（读回内容地址为证），回滚失败同样入账并告警。
//
// 身份前置（D-03 的产物在这里成为门禁）：源快照没有 `dataset_snapshot_hash` ⇒
// `ErrIdentityMissing`；没有湖侧内容地址 ⇒ `ErrIdentityIncomparable`（无法证明
// 源与目标同内容，不许转正）。
//
// D-08 的扩展点：本段的 `RolledBack` / `Result` / `Error` 会被快照回退复用；
// D-08 只管查询侧的回退与冻结，不改本段的转正方向与记账形状。

// ErrPromotionDirection 表示转正方向不被允许（生产反写研发）。
var ErrPromotionDirection = errors.New("serving: promotion direction is not allowed")

// PromotionDirection 是转正的数据流向。
type PromotionDirection string

const (
	// PromoteResearchToProduction 是唯一允许的方向：研发湖 → 生产宽表。
	PromoteResearchToProduction PromotionDirection = "research_to_production"
	// PromoteProductionToResearch 是被显式拒绝的方向（生产反写研发）。
	PromoteProductionToResearch PromotionDirection = "production_to_research"
)

// PromotionResult 是一次转正的结果。
type PromotionResult string

const (
	// PromotionSucceeded 表示转正成功：目标读回的内容地址与源一致。
	PromotionSucceeded PromotionResult = "succeeded"
	// PromotionFailed 表示转正失败（写失败 / 读回不一致 / 回滚失败）。
	PromotionFailed PromotionResult = "failed"
)

// PromotionRequest 是一次转正的请求。
type PromotionRequest struct {
	// Source 是源快照身份（D-03），必须带 `Hash` 与湖侧内容地址。
	Source DatasetIdentity
	// Target 是目标分区坐标（D-01 口径）。
	Target lake.Partition
	// Direction 必须显式给出：空值不是「默认值」，是调用方没想清楚方向。
	Direction PromotionDirection
	// Operator 是发起转正的人/进程，进账。
	Operator string
}

// PromotionRecord 是一次转正的账目。
type PromotionRecord struct {
	// SourceHash 是源快照的 `dataset_snapshot_hash`。
	SourceHash string `json:"source_hash"`
	// SourceContentHash 是源快照的湖侧内容地址（D-01 口径）。
	SourceContentHash string `json:"source_content_hash"`
	// TargetHash 是目标分区**读回**的内容地址；写失败时为空。
	TargetHash string `json:"target_hash,omitempty"`
	// PreviousHash 是转正前目标分区的内容地址（空串 = 分区此前不存在）。
	PreviousHash string             `json:"previous_hash,omitempty"`
	Target       lake.Partition     `json:"target"`
	Direction    PromotionDirection `json:"direction"`
	Operator     string             `json:"operator"`
	StartedAt    time.Time          `json:"started_at"`
	FinishedAt   time.Time          `json:"finished_at"`
	Result       PromotionResult    `json:"result"`
	// RolledBack 表示失败后目标分区已回到 `PreviousHash`。
	RolledBack bool `json:"rolled_back"`
	// Error 是失败原因（含回滚失败的原因），成功时为空。
	Error string `json:"error,omitempty"`
}

// PromotionSink 是转正的目标端（生产宽表 / 湖）。
//
// 实现约定：`Write` 返回的是**目标侧读回**的内容地址，必须按 D-01 的湖侧口径
// 计算（`internal/lake`）；`Restore` 把分区恢复成 `previous`（空串表示分区
// 此前不存在 ⇒ 删掉本次写入）。本包不落盘、不碰 `internal/store` 写面。
type PromotionSink interface {
	// Current 返回目标分区当前内容地址（空串 = 分区不存在）。
	Current(ctx context.Context, target lake.Partition) (string, error)
	// Write 把源快照写到目标分区，返回读回的内容地址。
	Write(ctx context.Context, source DatasetIdentity, target lake.Partition) (string, error)
	// Restore 把目标分区回滚到 previous。
	Restore(ctx context.Context, target lake.Partition, previous string) error
}

// PromotionLedger 是转正账本。成功与失败都追加，不许只记成功。
type PromotionLedger interface {
	Append(record PromotionRecord)
	Records() []PromotionRecord
}

// NewMemoryPromotionLedger 返回进程内账本（仓内还没有转正表的 owner，
// 落库版本等有表时再实现本接口）。
func NewMemoryPromotionLedger() PromotionLedger { return &memoryPromotionLedger{} }

type memoryPromotionLedger struct {
	mu      sync.Mutex
	records []PromotionRecord
}

func (l *memoryPromotionLedger) Append(record PromotionRecord) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.records = append(l.records, record)
}

func (l *memoryPromotionLedger) Records() []PromotionRecord {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]PromotionRecord(nil), l.records...)
}

// PromoterOptions 是 Promoter 的装配参数。
type PromoterOptions struct {
	// Sink 必填：没有目标端就没有转正。
	Sink PromotionSink
	// Ledger 可选；缺省进程内账本。
	Ledger PromotionLedger
	// Now 可选；缺省 time.Now（时间只进账，不进任何 hash）。
	Now func() time.Time
	// Alert 可选；失败与回滚失败时回调（告警口径由装配层定，本包只负责触发）。
	Alert func(PromotionRecord)
}

// Promoter 执行「研发 → 生产」转正：判前置 → 写目标 → 读回对账 → 失败回滚 → 记账。
type Promoter struct {
	sink   PromotionSink
	ledger PromotionLedger
	now    func() time.Time
	alert  func(PromotionRecord)
}

// NewPromoter 构造 Promoter；`Sink` 缺失即报错（fail-closed，不留到第一次转正才发现）。
func NewPromoter(opts PromoterOptions) (*Promoter, error) {
	if opts.Sink == nil {
		return nil, fmt.Errorf("%w: promotion sink is nil", ErrInvalidParameter)
	}
	ledger := opts.Ledger
	if ledger == nil {
		ledger = NewMemoryPromotionLedger()
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	return &Promoter{sink: opts.Sink, ledger: ledger, now: now, alert: opts.Alert}, nil
}

// Promote 执行一次转正并返回账目（失败时账目仍返回，错误同时返回）。
//
// 校验顺序是刻意的：先判方向与身份，再读目标分区——方向不对或身份不成立时
// **不碰目标端**（反向调用不得产生任何写或回滚）。
func (p *Promoter) Promote(ctx context.Context, req PromotionRequest) (PromotionRecord, error) {
	if req.Direction != PromoteResearchToProduction {
		return PromotionRecord{}, fmt.Errorf("%w: %q（只允许 %q）",
			ErrPromotionDirection, req.Direction, PromoteResearchToProduction)
	}
	if strings.TrimSpace(req.Operator) == "" {
		return PromotionRecord{}, fmt.Errorf("%w: operator", ErrMissingParameter)
	}
	if err := req.Target.Validate(); err != nil {
		return PromotionRecord{}, fmt.Errorf("%w: target: %v", ErrInvalidParameter, err)
	}
	if req.Source.Hash == "" {
		return PromotionRecord{}, fmt.Errorf("%w: source dataset_snapshot_hash", ErrIdentityMissing)
	}
	if req.Source.LakeContentHash == "" {
		return PromotionRecord{}, fmt.Errorf("%w: source lake content hash", ErrIdentityIncomparable)
	}
	if err := partitionWithinWindow(req.Target, req.Source.Components.WindowStart, req.Source.Components.WindowEnd); err != nil {
		return PromotionRecord{}, err
	}

	record := PromotionRecord{
		SourceHash:        req.Source.Hash,
		SourceContentHash: req.Source.LakeContentHash,
		Target:            req.Target,
		Direction:         req.Direction,
		Operator:          strings.TrimSpace(req.Operator),
		StartedAt:         p.now().UTC(),
	}

	previous, err := p.sink.Current(ctx, req.Target)
	if err != nil {
		record.PreviousHash = previous
		// 读不到目标分区 = 还没写，**不能回滚**：此时 `previous` 不可知，
		// 拿它去 Restore 等于用一份猜出来的状态覆盖目标分区。
		return p.finish(ctx, record, false, fmt.Errorf("serving: read target partition: %w", err))
	}
	record.PreviousHash = previous

	readBack, err := p.sink.Write(ctx, req.Source, req.Target)
	if err != nil {
		return p.finish(ctx, record, true, fmt.Errorf("serving: write target partition: %w", err))
	}
	record.TargetHash = readBack
	if readBack != req.Source.LakeContentHash {
		return p.finish(ctx, record, true, fmt.Errorf("%w: 目标读回 %s ≠ 源 %s",
			ErrIdentityMismatch, readBack, req.Source.LakeContentHash))
	}

	record.Result = PromotionSucceeded
	record.FinishedAt = p.now().UTC()
	p.ledger.Append(record)
	return record, nil
}

// finish 收尾一条失败账目：按需回滚目标分区、记账、告警。
//
// `rollback` 为 false 只用于「还没写就失败」的路径（例如读目标分区失败）：
// 那时 `PreviousHash` 不可知，回滚只会把目标分区清成猜出来的状态。
func (p *Promoter) finish(ctx context.Context, record PromotionRecord, rollback bool, cause error) (PromotionRecord, error) {
	record.Result = PromotionFailed
	record.Error = cause.Error()
	if rollback {
		if err := p.sink.Restore(ctx, record.Target, record.PreviousHash); err != nil {
			// 回滚失败比转正失败更严重：账上必须同时留两条原因，不许只留一条。
			record.Error += "; rollback failed: " + err.Error()
		} else {
			record.RolledBack = true
		}
	}
	record.FinishedAt = p.now().UTC()
	p.ledger.Append(record)
	if p.alert != nil {
		p.alert(record)
	}
	return record, cause
}
