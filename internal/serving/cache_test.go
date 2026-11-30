package serving

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ruoxizhnya/tellurion-contracts/domain/market"
	contracts "github.com/ruoxizhnya/tellurion-contracts/engine"
	"github.com/stretchr/testify/require"
)

func cacheFixture(t *testing.T) (hash string, meta Metadata, calendar []time.Time, bars map[string][]market.OHLCV) {
	t.Helper()
	calendar = []time.Time{utcDay(2026, 10, 22), utcDay(2026, 10, 23)}
	meta = Metadata{
		Universe:        []string{"600000.SH"},
		UniverseHash:    contracts.UniverseHash([]string{"600000.SH"}),
		WindowStart:     utcDay(2026, 10, 22),
		WindowEnd:       utcDay(2026, 10, 23),
		Frequency:       "1d",
		DataVersion:     "v1",
		CalendarHash:    contracts.CalendarHash(calendar),
		AdjustmentBasis: "qfq",
		AsOf:            utcDay(2026, 10, 24),
	}
	hash = meta.snapshotInput(calendar).Hash()
	bars = map[string][]market.OHLCV{"600000.SH": {dailyBar("600000.SH", utcDay(2026, 10, 22), 10)}}
	return
}

func TestCache_StoreIsIdempotentForIdenticalContent(t *testing.T) {
	c := NewCache()
	hash, meta, calendar, bars := cacheFixture(t)

	first, err := c.Store(hash, meta, calendar, bars)
	require.NoError(t, err)
	second, err := c.Store(hash, meta, calendar, bars)
	require.NoError(t, err)
	require.Equal(t, first, second)
}

// `as_of` 是求值坐标，不是身份（CORE/DATA-V2-SNAPSHOT-ASOF-NOT-IDENTITY）：
// 同 hash、内容一致、`as_of` 推进 ⇒ 幂等命中同一快照，不报 500。
func TestCache_StoreIgnoresAsOfForSameHash(t *testing.T) {
	c := NewCache()
	hash, meta, calendar, bars := cacheFixture(t)
	first, err := c.Store(hash, meta, calendar, bars)
	require.NoError(t, err)

	later := meta
	later.AsOf = meta.AsOf.Add(6 * time.Hour)
	second, err := c.Store(hash, later, calendar, bars)
	require.NoError(t, err, "as_of 不进身份等值比较，第二次 resolve 不许 500")

	// 快照的 as_of 记录的是**首次物化**的求值坐标（可追溯），不随后续请求漂移。
	require.True(t, second.Metadata.AsOf.Equal(first.Metadata.AsOf))
	require.Equal(t, first.Hash, second.Hash)
}

// 身份分量（这里用 data_version）不同、hash 却相同 ⇒ 仍是缓存串号，必须拒。
func TestCache_StoreRejectsDifferentIdentityForSameHash(t *testing.T) {
	c := NewCache()
	hash, meta, calendar, bars := cacheFixture(t)
	_, err := c.Store(hash, meta, calendar, bars)
	require.NoError(t, err)

	other := meta
	other.DataVersion = "v2"
	_, err = c.Store(hash, other, calendar, bars)
	require.ErrorIs(t, err, ErrSnapshotMismatch)
}

func TestCache_StoreRejectsDifferentContentForSameHash(t *testing.T) {
	c := NewCache()
	hash, meta, calendar, bars := cacheFixture(t)
	_, err := c.Store(hash, meta, calendar, bars)
	require.NoError(t, err)

	other := map[string][]market.OHLCV{"600000.SH": {dailyBar("600000.SH", utcDay(2026, 10, 22), 11)}}
	_, err = c.Store(hash, meta, calendar, other)
	require.ErrorIs(t, err, ErrSnapshotMismatch)
}

func TestCache_StoreRejectsInconsistentMetadataEcho(t *testing.T) {
	t.Run("universe hash", func(t *testing.T) {
		c := NewCache()
		hash, meta, calendar, bars := cacheFixture(t)
		meta.UniverseHash = "drifted"
		_, err := c.Store(hash, meta, calendar, bars)
		require.ErrorIs(t, err, ErrSnapshotMismatch, "回显与 Universe 不同源必须拒收")
	})
	t.Run("calendar hash", func(t *testing.T) {
		c := NewCache()
		hash, meta, calendar, bars := cacheFixture(t)
		meta.CalendarHash = "drifted"
		_, err := c.Store(hash, meta, calendar, bars)
		require.ErrorIs(t, err, ErrSnapshotMismatch)
	})
}

func TestCache_GetUnknownHash(t *testing.T) {
	_, err := NewCache().Get("nope")
	require.ErrorIs(t, err, ErrSnapshotNotFound)
}

func TestCache_GetReturnsIndependentCopies(t *testing.T) {
	c := NewCache()
	hash, meta, calendar, bars := cacheFixture(t)
	_, err := c.Store(hash, meta, calendar, bars)
	require.NoError(t, err)

	first, err := c.Get(hash)
	require.NoError(t, err)
	first.Bars["600000.SH"][0].Close = 999
	first.Metadata.Universe[0] = "hacked"

	second, err := c.Get(hash)
	require.NoError(t, err)
	require.Equal(t, 10.0, second.Bars["600000.SH"][0].Close)
	require.Equal(t, []string{"600000.SH"}, second.Metadata.Universe)
}

func TestCache_GetDetectsTamperedMetadata(t *testing.T) {
	c := NewCache()
	hash, meta, calendar, bars := cacheFixture(t)
	_, err := c.Store(hash, meta, calendar, bars)
	require.NoError(t, err)

	// 模拟缓存内容被改：metadata 变了但 hash 没变 ⇒ 重算即失配。
	// 只有这一份快照、没有同口径的上一份可回退 ⇒ 冻结（`I-V21.P5`）。
	c.entries[hash].metadata.DataVersion = "tampered"
	ds, err := c.Get(hash)
	require.ErrorIs(t, err, ErrSnapshotFrozen)
	require.Contains(t, err.Error(), "recomputed as", "冻结错误必须保留串号原因")
	require.Equal(t, Dataset{}, ds)
}

func TestCache_GetDetectsTamperedContent(t *testing.T) {
	c := NewCache()
	hash, meta, calendar, bars := cacheFixture(t)
	_, err := c.Store(hash, meta, calendar, bars)
	require.NoError(t, err)

	c.entries[hash].digest = "0000000000000000000000000000000000000000000000000000000000000000"
	ds, err := c.Get(hash)
	require.ErrorIs(t, err, ErrSnapshotFrozen, "没有可回退的上一快照 ⇒ 冻结，不给错数")
	require.Contains(t, err.Error(), "content fingerprint drifted")
	require.Equal(t, Dataset{}, ds)
}

func TestCache_ConcurrentStoresOfSameSnapshot(t *testing.T) {
	c := NewCache()
	hash, meta, calendar, bars := cacheFixture(t)

	var wg sync.WaitGroup
	errs := make([]error, 16)
	for i := range errs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, errs[i] = c.Store(hash, meta, calendar, bars)
		}(i)
	}
	wg.Wait()

	for i, err := range errs {
		require.NoError(t, err, "concurrent identical stores must be idempotent (goroutine %d)", i)
	}
	ds, err := c.Get(hash)
	require.NoError(t, err)
	require.Len(t, ds.Bars["600000.SH"], 1)
}

// ─── 快照回退与冻结（`I-V21.P5`）────────────────────────────────

// fallbackSnapshot 构造同口径、指定 `data_version` 与收盘价的一份快照。
func fallbackSnapshot(t *testing.T, version string, close float64) (string, Metadata, []time.Time, map[string][]market.OHLCV) {
	t.Helper()
	calendar := []time.Time{utcDay(2026, 10, 22), utcDay(2026, 10, 23)}
	meta := identityMetadata(calendar)
	meta.DataVersion = version
	hash := meta.snapshotInput(calendar).Hash()
	bars := map[string][]market.OHLCV{"600000.SH": {dailyBar("600000.SH", calendar[0], close)}}
	return hash, meta, calendar, bars
}

func newFallbackCache(t *testing.T, limit int) (*Cache, *[]FallbackEvent) {
	t.Helper()
	events := make([]FallbackEvent, 0, 4)
	cache := NewCacheWithOptions(CacheOptions{
		PreviousSnapshots: limit,
		Alert:             func(event FallbackEvent) { events = append(events, event) },
		Now:               func() time.Time { return utcDay(2026, 12, 1) },
	})
	return cache, &events
}

// corrupt 模拟缓存条目被改坏：内容指纹与真实内容不符 ⇒ 自证失败。
func corrupt(c *Cache, hash string) {
	c.entries[hash].digest = strings.Repeat("0", 64)
}

func TestSnapshotFallback(t *testing.T) {
	t.Run("当前快照坏 ⇒ 服务上一快照并标记 fallback + 告警", func(t *testing.T) {
		cache, events := newFallbackCache(t, 0)
		oldHash, oldMeta, calendar, oldBars := fallbackSnapshot(t, "1d:2026-10-23+n=2#c=0011223344556677", 10)
		newHash, newMeta, _, newBars := fallbackSnapshot(t, "1d:2026-10-23+n=2#c=0011223344556678", 11)
		_, err := cache.Store(oldHash, oldMeta, calendar, oldBars)
		require.NoError(t, err)
		_, err = cache.Store(newHash, newMeta, calendar, newBars)
		require.NoError(t, err)

		// 正常取回：不带回退标记。
		plain, err := cache.Get(oldHash)
		require.NoError(t, err)
		require.False(t, plain.Fallback)
		require.Empty(t, plain.FallbackFrom)

		corrupt(cache, newHash)
		ds, err := cache.Get(newHash)
		require.NoError(t, err, "回退成功不是错误：告警代替 500")
		require.True(t, ds.Fallback, "回退必须显式标记，不冒充原快照")
		require.Equal(t, newHash, ds.FallbackFrom)
		require.Equal(t, oldHash, ds.Hash)
		require.Equal(t, 10.0, ds.Bars["600000.SH"][0].Close, "服务的是上一快照的内容")

		require.Len(t, *events, 1)
		event := (*events)[0]
		require.Equal(t, newHash, event.RequestedHash)
		require.Equal(t, oldHash, event.ServedHash)
		require.False(t, event.Frozen)
		require.Contains(t, event.Reason, "content fingerprint drifted")
		require.True(t, event.At.Equal(utcDay(2026, 12, 1)))
	})

	t.Run("两个都坏 ⇒ 冻结：零值 Dataset，错误里能看出请求与候选", func(t *testing.T) {
		cache, events := newFallbackCache(t, 0)
		oldHash, oldMeta, calendar, oldBars := fallbackSnapshot(t, "1d:2026-10-23+n=2#c=0011223344556677", 10)
		newHash, newMeta, _, newBars := fallbackSnapshot(t, "1d:2026-10-23+n=2#c=0011223344556678", 11)
		_, err := cache.Store(oldHash, oldMeta, calendar, oldBars)
		require.NoError(t, err)
		_, err = cache.Store(newHash, newMeta, calendar, newBars)
		require.NoError(t, err)

		corrupt(cache, newHash)
		corrupt(cache, oldHash)
		ds, err := cache.Get(newHash)
		require.ErrorIs(t, err, ErrSnapshotFrozen)
		require.Equal(t, Dataset{}, ds, "冻结不得返回任何数据（零值，而不是「空但 200」）")
		require.Contains(t, err.Error(), newHash, "冻结错误必须写出请求的是哪个 hash")
		require.Contains(t, err.Error(), oldHash, "冻结错误必须写出试过哪些候选")

		require.Len(t, *events, 1)
		event := (*events)[0]
		require.True(t, event.Frozen)
		require.Equal(t, newHash, event.RequestedHash)
		require.Empty(t, event.ServedHash)
	})

	t.Run("跨 adjustment_basis 不回退（反例）", func(t *testing.T) {
		cache, events := newFallbackCache(t, 0)
		qfqHash, qfqMeta, calendar, qfqBars := fallbackSnapshot(t, "1d:2026-10-23+n=2#c=0011223344556677", 10)
		_, hfqMeta, _, hfqBars := fallbackSnapshot(t, "1d:2026-10-23+n=2#c=0011223344556678", 20)
		hfqMeta.AdjustmentBasis = "hfq"
		hfqHash := hfqMeta.snapshotInput(calendar).Hash()
		_, err := cache.Store(qfqHash, qfqMeta, calendar, qfqBars)
		require.NoError(t, err)
		_, err = cache.Store(hfqHash, hfqMeta, calendar, hfqBars)
		require.NoError(t, err)

		corrupt(cache, hfqHash)
		ds, err := cache.Get(hfqHash)
		require.ErrorIs(t, err, ErrSnapshotFrozen, "口径不同不是「上一版」，拿 qfq 顶替 hfq 等于换口径")
		require.Equal(t, Dataset{}, ds)
		require.Len(t, *events, 1)
		require.True(t, (*events)[0].Frozen)
		require.Contains(t, err.Error(), "均不可用")
	})

	t.Run("索引只留最近 N 个：更早的不可用即冻结", func(t *testing.T) {
		cache, _ := newFallbackCache(t, 2)
		v1, m1, calendar, b1 := fallbackSnapshot(t, "1d:2026-10-23+n=2#c=0011223344556671", 10)
		v2, m2, _, b2 := fallbackSnapshot(t, "1d:2026-10-23+n=2#c=0011223344556672", 11)
		v3, m3, _, b3 := fallbackSnapshot(t, "1d:2026-10-23+n=2#c=0011223344556673", 12)
		for _, item := range []struct {
			hash string
			meta Metadata
			bars map[string][]market.OHLCV
		}{{v1, m1, b1}, {v2, m2, b2}, {v3, m3, b3}} {
			_, err := cache.Store(item.hash, item.meta, calendar, item.bars)
			require.NoError(t, err)
		}
		require.Len(t, cache.lineage[snapshotLineageKey(m3)], 2, "每个口径只保留最近 N 个")

		corrupt(cache, v3)
		ds, err := cache.Get(v3)
		require.NoError(t, err)
		require.Equal(t, v2, ds.Hash, "回退到紧邻的上一份")
		require.True(t, ds.Fallback)

		corrupt(cache, v2)
		ds, err = cache.Get(v3)
		require.ErrorIs(t, err, ErrSnapshotFrozen, "v1 已不在索引里，不得再往前捞")
		require.Equal(t, Dataset{}, ds)
	})

	t.Run("未知 hash 不回退：那是「没这个快照」，不是「快照坏了」", func(t *testing.T) {
		cache, events := newFallbackCache(t, 0)
		hash, meta, calendar, bars := fallbackSnapshot(t, "1d:2026-10-23+n=2#c=0011223344556677", 10)
		_, err := cache.Store(hash, meta, calendar, bars)
		require.NoError(t, err)

		_, err = cache.Get("no-such-hash")
		require.ErrorIs(t, err, ErrSnapshotNotFound)
		require.Empty(t, *events, "404 既不回退也不告警")
	})
}
