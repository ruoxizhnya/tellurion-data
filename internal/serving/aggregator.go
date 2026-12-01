package serving

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/ruoxizhnya/tellurion-contracts/domain/market"
	contracts "github.com/ruoxizhnya/tellurion-contracts/engine"

	"tellurion-data/internal/normalize"
)

// Options 是 Aggregator 的装配参数。四个 port 全部必填（缺一个就报错，
// 不做「默认读某个表」的隐式装配）。
type Options struct {
	Bars     BarSource
	Universe UniverseResolver
	Calendar TradingCalendar
	Versions DataVersioner
	// Cache 可选；为 nil 时用进程内空缓存（同 hash 强幂等）。
	Cache *Cache
	// Identities 可选；为 nil 时用进程内登记面（`NewMemoryIdentityRegistry`）。
	//
	// 登记面是「按 hash 查这一版快照」的唯一来源（`DATA-V2-DATASET-IDENTITY-READ`）。
	// 进程内形态重启即丢：那之后身份查询一律 404（fail-closed），不会给出
	// 现算的当前库内容冒充历史；需要跨重启可查就要装
	// `NewFileIdentityRegistry`。
	Identities IdentityRegistry
	// Now 可选；为 nil 时用 time.Now。只用来给票池解析的 PIT 判据封顶
	// （as_of 晚于今天不报 PIT 可用）——时钟从装配层进，port 实现不读钟。
	Now func() time.Time
}

// Aggregator 是供给面的唯一入口：`Resolve` 物化一次数据集，`Snapshot`
// 按 hash 取回。并发安全取决于注入的 port 是否并发安全（本类型只持不可变
// 引用，缓存自身加锁）。
type Aggregator struct {
	bars       BarSource
	universe   UniverseResolver
	calendar   TradingCalendar
	versions   DataVersioner
	cache      *Cache
	identities IdentityRegistry
	now        func() time.Time
}

// New 构造 Aggregator。任一必填 port 为 nil ⇒ 报错（fail-closed：缺装配
// 的进程不该在第一次请求时才发现）。
func New(opts Options) (*Aggregator, error) {
	if opts.Bars == nil {
		return nil, fmt.Errorf("%w: bar source is nil", ErrInvalidParameter)
	}
	if opts.Universe == nil {
		return nil, fmt.Errorf("%w: universe resolver is nil", ErrInvalidParameter)
	}
	if opts.Calendar == nil {
		return nil, fmt.Errorf("%w: trading calendar is nil", ErrInvalidParameter)
	}
	if opts.Versions == nil {
		return nil, fmt.Errorf("%w: data versioner is nil", ErrInvalidParameter)
	}
	cache := opts.Cache
	if cache == nil {
		cache = NewCache()
	}
	identities := opts.Identities
	if identities == nil {
		identities = NewMemoryIdentityRegistry()
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	return &Aggregator{
		bars:       opts.Bars,
		universe:   opts.Universe,
		calendar:   opts.Calendar,
		versions:   opts.Versions,
		cache:      cache,
		identities: identities,
		now:        now,
	}, nil
}

// Resolve 按五步物化一次数据集并返回其 hash 与六分量回显。
//
// 顺序是刻意的：**先聚合、后 PIT 过滤**。bucket 内任一条 1m bar 的可见时刻
// 都不晚于 bucket 结束，若先过滤再聚合，一个「看起来完整」的 bucket 可能
// 实际缺尾 —— 那种半桶会被下游当成真实行情。
func (a *Aggregator) Resolve(ctx context.Context, req ResolveRequest) (ResolveResult, error) {
	if err := req.Validate(); err != nil {
		return ResolveResult{}, err
	}

	resolution, err := a.universe.ResolveUniverse(ctx, UniverseRequest{
		Name:      strings.TrimSpace(req.Universe),
		IndexCode: strings.TrimSpace(req.IndexCode),
		Symbols:   req.Symbols,
		// AsOf 必须透传：拿今天的成分跑三年前的回测 = 幸存者偏差。
		AsOf: req.AsOf,
		// Today 是 PIT 判据的上界（as_of 晚于今天 ⇒ 不是可还原的时点）。
		// 时钟由装配层注入，port 实现不读钟。
		Today: dayUTC(a.now()),
	})
	if err != nil {
		return ResolveResult{}, fmt.Errorf("serving: resolve universe: %w", err)
	}
	symbols, err := normalizeSymbols(resolution.Symbols)
	if err != nil {
		return ResolveResult{}, err
	}
	if len(symbols) == 0 {
		return ResolveResult{}, ErrEmptyUniverse
	}

	calendar, err := a.calendar.TradingDays(ctx, req.From, req.To)
	if err != nil {
		return ResolveResult{}, fmt.Errorf("serving: trading days: %w", err)
	}
	if err := validateCalendar(calendar); err != nil {
		return ResolveResult{}, err
	}

	version, err := a.versions.DataVersion(ctx, req.Frequency)
	if err != nil {
		return ResolveResult{}, fmt.Errorf("serving: data version: %w", err)
	}
	version = strings.TrimSpace(version)
	// 空版本 = 「未登记」（DATA-V2-RESOLVE-AUTH）：它不是失败，也不是 401/404。
	// 原样空串进 hash 分量，resolve 回 200；消费方见到空串才降级成 unregistered，
	// 而「鉴权配错」必须是另一个可判定的失败（401 + `unauthenticated`）。
	// 空串不拼内容指纹：那是已登记版本才有的第四段。

	source := sourceFrequency(req.Frequency)
	// 读面 PIT 闸门（ADR-049 D1：可见性过滤的唯一执行点在 data 读面）。
	//
	// 源频率 = 目标频率（1d / 1m）时直接在读面过闸：拿到的已经是「as_of 可见」
	// 的行，且被挡下的行数可数。15m 必须先聚合后过滤（半桶不得提前放行，见
	// TestResolve_AggregatesBeforePITFiltering），那条路径读原样行、由下方
	// `normalize.VisibleAsOf`（同一谓词）终审。
	var bars []market.OHLCV
	if source == req.Frequency {
		read, err := a.bars.ReadBarsAsOf(ctx, symbols, req.From, req.To, source, req.AsOf)
		if err != nil {
			return ResolveResult{}, fmt.Errorf("serving: read bars: %w", err)
		}
		if read.PIT.DroppedUnknown > 0 {
			// 缺 knowledge_time 的行已被读面排除并计数：不许当成「这几天没数据」。
			return ResolveResult{}, fmt.Errorf("%w: %d row(s) dropped in %s..%s",
				ErrPITKnowledgeTimeMissing, read.PIT.DroppedUnknown,
				req.From.Format(time.RFC3339), req.To.Format(time.RFC3339))
		}
		bars = read.Bars
	} else {
		bars, err = a.bars.ReadBars(ctx, symbols, req.From, req.To, source)
		if err != nil {
			return ResolveResult{}, fmt.Errorf("serving: read bars: %w", err)
		}
	}
	if source == req.Frequency {
		if err := normalize.ValidateFrequency(bars, req.Frequency); err != nil {
			return ResolveResult{}, err
		}
	} else {
		bars, err = normalize.Aggregate(bars, req.Frequency)
		if err != nil {
			return ResolveResult{}, err
		}
	}

	bars, err = normalize.VisibleAsOf(bars, req.AsOf)
	if err != nil {
		return ResolveResult{}, err
	}
	// PIT 过滤保持输入顺序；物化前统一排序，保证同输入同字节。
	normalize.SortBars(bars)

	grouped, err := groupBySymbol(bars, symbols)
	if err != nil {
		return ResolveResult{}, err
	}

	// 内容指纹只算一次：它既是 data_version 的第四段，也是缓存条目与
	// `Dataset.Digest` 的指纹（同源，不再各自编码一遍）。
	_, digest, err := encodeBars(grouped)
	if err != nil {
		return ResolveResult{}, err
	}
	if version != "" {
		version = composeDataVersion(version, symbols, digest)
	}

	meta := Metadata{
		Universe:        symbols,
		UniverseHash:    contracts.UniverseHash(symbols),
		WindowStart:     req.From,
		WindowEnd:       req.To,
		Frequency:       req.Frequency.String(),
		DataVersion:     version,
		CalendarHash:    contracts.CalendarHash(calendar),
		AdjustmentBasis: req.adjustment(),
		AsOf:            req.AsOf,
	}
	hash := meta.snapshotInput(calendar).Hash()

	dataset, err := a.cache.store(hash, meta, calendar, grouped, digest)
	if err != nil {
		return ResolveResult{}, err
	}
	// 统一身份由 `meta` 单一来源派生（`DatasetIdentity` 的 hash 与 `hash` 同源）；
	// 未登记 data_version ⇒ 身份缺失，按既有裁决不携带身份、不改 resolve 结果。
	identity, err := identityOrAbsent(meta, calendar, IdentitySampling{
		Rows:    int64(len(bars)),
		Symbols: len(grouped),
		Digest:  digest,
	})
	if err != nil {
		return ResolveResult{}, err
	}
	// 身份登记（ADR-043 D3 / T2）：只登记身份成立的快照（未登记 data_version
	// ⇒ identity 为 nil，不登记）。登记失败即 resolve 失败 —— 登记不成立却
	// 对外声称「这份 hash 有身份」是第二真相。
	if identity != nil {
		if err := a.identities.Register(RegisteredSnapshot{
			Identity:    *identity,
			AsOf:        dataset.Metadata.AsOf,
			ResolvedAt:  a.now().UTC(),
			PITEligible: resolution.PITEligible,
		}); err != nil {
			return ResolveResult{}, fmt.Errorf("serving: register dataset identity: %w", err)
		}
	}
	return ResolveResult{
		Hash:        dataset.Hash,
		Metadata:    dataset.Metadata,
		PITEligible: resolution.PITEligible,
		Identity:    identity,
	}, nil
}

// Snapshot 按 hash 取回已物化的数据集（404 / 缓存串号 500 的判据在 Cache）。
func (a *Aggregator) Snapshot(hash string) (Dataset, error) {
	trimmed := strings.TrimSpace(hash)
	if trimmed == "" {
		return Dataset{}, fmt.Errorf("%w: dataset hash is empty", ErrMissingParameter)
	}
	return a.cache.Get(trimmed)
}

// RegisteredIdentity 按 hash 查**已登记**的快照身份（`DATA-V2-DATASET-IDENTITY-READ`）。
//
// 它只读登记面：未登记（含「从未 resolve 过」与「当时 data_version 未登记、
// 身份不成立」两种）⇒ `ErrIdentityNotRegistered`，**不**现算当前库冒充历史。
// 这让「这段行情属于哪一版数据、什么时候可见」成为可判定的问题，而不是
// 只能靠进程内缓存的存在性推断。
func (a *Aggregator) RegisteredIdentity(hash string) (RegisteredSnapshot, error) {
	return a.identities.Lookup(hash)
}

// sourceFrequency 是「目标频率 → 读哪张表」的唯一映射。
//
//   - 15m：读 1m 再聚合（15m **不物化**，见 docs/dataflow.md §1）；
//   - 1d：直接读日线表（不从分钟合成 —— 日线口径会随分钟数据完整度漂移）；
//   - 1m：原样读。
func sourceFrequency(target market.Frequency) market.Frequency {
	switch target {
	case market.Freq15m:
		return market.Freq1m
	case market.Freq1d:
		return market.Freq1d
	default:
		return market.Freq1m
	}
}

// dayUTC 把时刻截到 UTC 日期：成分区间按日期比对，带时刻会在日切后
// 让「今天」出现半天误差。
func dayUTC(t time.Time) time.Time {
	u := t.UTC()
	return time.Date(u.Year(), u.Month(), u.Day(), 0, 0, 0, 0, time.UTC)
}

// groupBySymbol 把有序 bars 折成 map，并拒绝票池外的 symbol。
//
// 窗口内没有数据的 symbol **直接缺席**（不补空序列）：补一个空切片会让
// 「停牌」与「没请求」两种语义在下游不可分辨。
func groupBySymbol(bars []market.OHLCV, universe []string) (map[string][]market.OHLCV, error) {
	known := make(map[string]struct{}, len(universe))
	for _, s := range universe {
		known[s] = struct{}{}
	}
	out := make(map[string][]market.OHLCV, len(universe))
	for _, b := range bars {
		if _, ok := known[b.Symbol]; !ok {
			return nil, fmt.Errorf("%w: %s at %s", ErrUnexpectedSymbol, b.Symbol, b.Date.Format(time.RFC3339))
		}
		out[b.Symbol] = append(out[b.Symbol], b)
	}
	return out, nil
}
