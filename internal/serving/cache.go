package serving

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/ruoxizhnya/tellurion-contracts/domain/market"
)

// Cache 是按 `dataset_snapshot_hash` 寻址的内存快照缓存。
//
// 语义（`tellurion-data:docs/api-schema.md` §3）：强幂等——同一 hash 的内容
// 一旦落定就不许原地改；内容变必然是**新 hash**。因此 `Store` 对同 hash 的
// 两次写入只允许「完全相同」，任何差异都报 `ErrSnapshotMismatch`，而不是
// 覆盖（覆盖 = 悄悄让历史 hash 指向另一份数据）。
//
// 快照回退（`I-V21.P5`）：每个**口径**（universe/window/frequency/adjustment_basis）
// 保留最近 N 个落定过的 hash。取数时当前快照自证失败就退到同口径的上一份
// 可用快照并告警；同口径没有可用快照即**冻结**（`ErrSnapshotFrozen`），
// 宁可不可用也不给错数。跨 `adjustment_basis` 永不互替。
type Cache struct {
	mu      sync.RWMutex
	entries map[string]*cacheEntry
	// lineage 是口径键 → 最近 N 个 hash（新的在前）。
	lineage map[string][]string
	limit   int
	alert   func(FallbackEvent)
	now     func() time.Time
}

type cacheEntry struct {
	metadata Metadata
	calendar []time.Time
	bars     map[string][]market.OHLCV
	digest   string
	// key 是落定时记下的口径键（见 snapshotLineageKey）：回退按它找同口径的
	// 上一快照，不受条目内容后来被篡改的影响。
	key string
}

// SnapshotFallbackLimit 是每个口径默认保留的上一快照数量。
const SnapshotFallbackLimit = 3

// ErrSnapshotFrozen 是快照冻结：当前快照自证失败，且同口径没有一份能自证的
// 上一快照。语义是「宁可不可用，不给错数」（`ADR-049` D4 同款 fail-closed）：
// 返回这条错误，不返回空集，也不回退到别的口径。
var ErrSnapshotFrozen = errors.New("serving: dataset snapshots are frozen")

// FallbackEvent 是一次快照回退 / 冻结的告警事件（告警口径由装配层定）。
type FallbackEvent struct {
	// RequestedHash 是本次请求的 hash（自证失败的那个）。
	RequestedHash string `json:"requested_hash"`
	// ServedHash 是实际服务的上一快照 hash；冻结时为空。
	ServedHash string `json:"served_hash,omitempty"`
	// Frozen 为 true 表示没有可服务的快照（降级为冻结）。
	Frozen bool `json:"frozen"`
	// Reason 是当前快照自证失败的原因。
	Reason string    `json:"reason"`
	At     time.Time `json:"at"`
}

// CacheOptions 是缓存的装配参数。
type CacheOptions struct {
	// PreviousSnapshots 是每个口径保留的上一快照数量；<=0 取 SnapshotFallbackLimit。
	PreviousSnapshots int
	// Alert 在回退与冻结时回调。
	Alert func(FallbackEvent)
	// Now 可选；缺省 time.Now（只进告警事件，不进任何 hash）。
	Now func() time.Time
}

// NewCache 返回空缓存（默认保留 3 个上一快照、不装告警）。
func NewCache() *Cache { return NewCacheWithOptions(CacheOptions{}) }

// NewCacheWithOptions 返回带装配参数的缓存。
func NewCacheWithOptions(opts CacheOptions) *Cache {
	limit := opts.PreviousSnapshots
	if limit <= 0 {
		limit = SnapshotFallbackLimit
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	return &Cache{
		entries: make(map[string]*cacheEntry),
		lineage: make(map[string][]string),
		limit:   limit,
		alert:   opts.Alert,
		now:     now,
	}
}

// Store 落一个快照并返回可交付的 Dataset。同 hash 重复写入是幂等的；
// 同 hash 不同内容 / 不同身份分量 ⇒ ErrSnapshotMismatch。`as_of` 只决定可见
// 上界、不是身份（`DATA-V2-SNAPSHOT-ASOF-NOT-IDENTITY`）：内容未变时 as_of
// 推进仍命中同一快照，快照里记录的 as_of 保持**首次物化**的求值坐标。
func (c *Cache) Store(hash string, metadata Metadata, calendar []time.Time, bars map[string][]market.OHLCV) (Dataset, error) {
	_, digest, err := encodeBars(bars)
	if err != nil {
		return Dataset{}, err
	}
	return c.store(hash, metadata, calendar, bars, digest)
}

// store 是 Store 的带 digest 版本：aggregator 已经为 data_version 算过一次
// 内容指纹，不再为落缓存重复做一次整批 JSON 编码。
func (c *Cache) store(hash string, metadata Metadata, calendar []time.Time, bars map[string][]market.OHLCV, digest string) (Dataset, error) {
	if err := metadata.validateEcho(calendar); err != nil {
		return Dataset{}, err
	}
	entry := &cacheEntry{
		metadata: metadata,
		calendar: append([]time.Time(nil), calendar...),
		bars:     cloneBars(bars),
		digest:   digest,
		key:      snapshotLineageKey(metadata),
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if existing, ok := c.entries[hash]; ok {
		if !sameMetadata(existing.metadata, entry.metadata) {
			return Dataset{}, fmt.Errorf("%w: %s already materialized with different identity metadata",
				ErrSnapshotMismatch, hash)
		}
		if existing.digest != entry.digest {
			return Dataset{}, fmt.Errorf("%w: %s already materialized with different content", ErrSnapshotMismatch, hash)
		}
		return existing.dataset(hash), nil
	}
	c.entries[hash] = entry
	c.remember(entry.key, hash)
	return entry.dataset(hash), nil
}

// Get 按 hash 取快照并自证；自证失败时回退到同口径的上一可用快照（`I-V21.P5`）。
//
//   - 没有这个 hash ⇒ ErrSnapshotNotFound（404）；**不回退**：那是「没这个快照」，
//     不是「快照坏了」；
//   - 自证失败（ErrSnapshotMismatch）⇒ 回退：服务上一份可用快照并置
//     `Fallback` / `FallbackFrom`，同时发一条 FallbackEvent；
//   - 同口径没有可用快照 ⇒ ErrSnapshotFrozen（不返回空集，也不跨口径顶替）。
func (c *Cache) Get(hash string) (Dataset, error) {
	ds, err := c.load(hash)
	if err == nil {
		return ds, nil
	}
	if !errors.Is(err, ErrSnapshotMismatch) {
		return Dataset{}, err
	}
	return c.fallback(hash, err)
}

// load 是一次不带回退的取数 + 自证。
func (c *Cache) load(hash string) (Dataset, error) {
	c.mu.RLock()
	entry, ok := c.entries[hash]
	c.mu.RUnlock()
	if !ok {
		return Dataset{}, fmt.Errorf("%w: %s", ErrSnapshotNotFound, hash)
	}
	if err := entry.metadata.validateEcho(entry.calendar); err != nil {
		return Dataset{}, err
	}
	if got := entry.metadata.snapshotInput(entry.calendar).Hash(); got != hash {
		return Dataset{}, fmt.Errorf("%w: %s recomputed as %s", ErrSnapshotMismatch, hash, got)
	}
	_, digest, err := encodeBars(entry.bars)
	if err != nil {
		return Dataset{}, err
	}
	if digest != entry.digest {
		return Dataset{}, fmt.Errorf("%w: %s content fingerprint drifted", ErrSnapshotMismatch, hash)
	}
	return entry.dataset(hash), nil
}

// fallback 按口径索引由新到旧找第一份能自证的快照。
//
// 候选只来自**同一个口径键**：不同 `adjustment_basis`（或不同 universe/window）
// 的快照不是「上一版」，拿它顶替等于悄悄换了口径。
func (c *Cache) fallback(requested string, cause error) (Dataset, error) {
	c.mu.RLock()
	var candidates []string
	if entry, ok := c.entries[requested]; ok {
		for _, candidate := range c.lineage[entry.key] {
			if candidate != requested {
				candidates = append(candidates, candidate)
			}
		}
	}
	c.mu.RUnlock()

	for _, candidate := range candidates {
		ds, err := c.load(candidate)
		if err != nil {
			continue
		}
		ds.Fallback = true
		ds.FallbackFrom = requested
		c.emit(FallbackEvent{
			RequestedHash: requested,
			ServedHash:    candidate,
			Reason:        cause.Error(),
			At:            c.now().UTC(),
		})
		return ds, nil
	}

	c.emit(FallbackEvent{
		RequestedHash: requested,
		Frozen:        true,
		Reason:        cause.Error(),
		At:            c.now().UTC(),
	})
	return Dataset{}, fmt.Errorf("%w: %s（同口径候选 %v 均不可用；原因: %v）",
		ErrSnapshotFrozen, requested, candidates, cause)
}

// remember 把 hash 记进口径索引：新的在前，去重，最多 limit 个。
func (c *Cache) remember(key, hash string) {
	list := c.lineage[key]
	for _, existing := range list {
		if existing == hash {
			return
		}
	}
	list = append([]string{hash}, list...)
	if len(list) > c.limit {
		list = list[:c.limit]
	}
	c.lineage[key] = list
}

// emit 触发告警回调（在锁外调用：回调里再摸缓存不会自锁）。
func (c *Cache) emit(event FallbackEvent) {
	if c.alert != nil {
		c.alert(event)
	}
}

// snapshotLineageKey 是「同一份快照的不同版本」的口径键：六分量里剔除
// `data_version`（回退到上一快照正是换了 data_version），保留 universe / window /
// frequency / adjustment_basis。跨 `adjustment_basis` 永不互替。
func snapshotLineageKey(m Metadata) string {
	return strings.Join([]string{
		m.UniverseHash,
		m.WindowStart.UTC().Format(time.RFC3339Nano),
		m.WindowEnd.UTC().Format(time.RFC3339Nano),
		m.Frequency,
		m.AdjustmentBasis,
	}, "|")
}

func (e *cacheEntry) dataset(hash string) Dataset {
	return Dataset{
		Hash:     hash,
		Metadata: cloneMetadata(e.metadata),
		Bars:     cloneBars(e.bars),
		Digest:   e.digest,
	}
}

func cloneMetadata(m Metadata) Metadata {
	m.Universe = append([]string(nil), m.Universe...)
	return m
}

// sameMetadata 比较 metadata 的**身份部分**：`as_of` 是求值坐标、不是身份，
// 先剔掉再比（内容变了 `data_version` 会变、hash 会变，不需要 as_of 兜底）。
// 其余字段 marshal 成 JSON 再比，免得逐字段维护一份会漂的等价实现。
func sameMetadata(a, b Metadata) bool {
	a.AsOf, b.AsOf = time.Time{}, time.Time{}
	ja, errA := json.Marshal(a)
	jb, errB := json.Marshal(b)
	if errA != nil || errB != nil {
		return false
	}
	return bytes.Equal(ja, jb)
}
