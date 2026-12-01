package serving

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ruoxizhnya/tellurion-contracts/domain/market"
	"github.com/stretchr/testify/require"
)

// 快照身份登记面（`DATA-V2-DATASET-IDENTITY-READ`）的判据。
//
// 这一组用例回答的都是同一句口径：**「哪一版数据、什么时候可见」必须可追，
// 且同一段行情不许两次取数不同却都叫成功**。所以每个断言都落在
// 「同 hash 必同值、异内容必异 hash、未登记必 404（不是现算）」上。

// fixedClock 返回固定时钟：登记时刻必须可复现，不能用真实墙钟写断言。
func fixedClock() func() time.Time {
	frozen := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	return func() time.Time { return frozen }
}

func registrySample(t *testing.T, resolvedAt time.Time) RegisteredSnapshot {
	t.Helper()
	calendar := []time.Time{utcDay(2026, 10, 22), utcDay(2026, 10, 23)}
	identity, err := identityMetadata(calendar).Identity(calendar, IdentitySampling{
		Rows: 4, Symbols: 2, Digest: "0123456789abcdef",
	})
	require.NoError(t, err)
	return RegisteredSnapshot{
		Identity: identity,
		// 登记只接受已登记版本：这个字段在登记时按形状派生，样例直接给 true。
		DataVersionRegistered: true,
		AsOf:                  utcDay(2026, 10, 24),
		ResolvedAt:            resolvedAt,
		PITEligible:           true,
	}
}

func TestMemoryIdentityRegistry(t *testing.T) {
	t.Run("登记后可原样查回", func(t *testing.T) {
		registry := NewMemoryIdentityRegistry()
		sample := registrySample(t, time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC))
		require.NoError(t, registry.Register(sample))

		got, err := registry.Lookup(sample.Identity.Hash)
		require.NoError(t, err)
		require.Equal(t, sample, got)
		require.True(t, got.DataVersionRegistered, "登记里的版本必须是登记形状")
	})

	t.Run("同 hash 重复登记幂等且保留首次可见时刻", func(t *testing.T) {
		registry := NewMemoryIdentityRegistry()
		first := registrySample(t, time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC))
		require.NoError(t, registry.Register(first))

		second := first
		second.ResolvedAt = first.ResolvedAt.Add(2 * time.Hour)
		require.NoError(t, registry.Register(second), "同内容二次 resolve 不该失败")

		got, err := registry.Lookup(first.Identity.Hash)
		require.NoError(t, err)
		require.Equal(t, first.ResolvedAt, got.ResolvedAt,
			"可见时刻是历史事实，第二次 resolve 不得把它推后")
	})

	t.Run("同 hash 异内容拒绝覆盖", func(t *testing.T) {
		registry := NewMemoryIdentityRegistry()
		first := registrySample(t, time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC))
		require.NoError(t, registry.Register(first))

		altered := first
		altered.Identity.Sampling.Digest = "ffffffffffffffff"
		err := registry.Register(altered)
		require.ErrorIs(t, err, ErrIdentityMismatch, "登记即事实：历史 hash 不许被改写成另一份内容")

		got, err := registry.Lookup(first.Identity.Hash)
		require.NoError(t, err)
		require.Equal(t, first.Identity.Sampling.Digest, got.Identity.Sampling.Digest)
	})

	t.Run("缺 hash / 缺 data_version 拒绝登记", func(t *testing.T) {
		registry := NewMemoryIdentityRegistry()
		sample := registrySample(t, time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC))

		noHash := sample
		noHash.Identity.Hash = ""
		require.ErrorIs(t, registry.Register(noHash), ErrMissingParameter)

		noVersion := sample
		noVersion.Identity.DataVersion = ""
		require.ErrorIs(t, registry.Register(noVersion), ErrIdentityMissing,
			"未登记 data_version 的快照没有身份，不许登记成空身份")
	})

	t.Run("未登记形状的版本仍登记，但显式标注不可复用", func(t *testing.T) {
		registry := NewMemoryIdentityRegistry()
		calendar := []time.Time{utcDay(2026, 10, 22), utcDay(2026, 10, 23)}
		meta := identityMetadata(calendar)
		meta.DataVersion = "tushare-2026.01" // 供应商批次号：非登记形状
		identity, err := meta.Identity(calendar, IdentitySampling{Rows: 4, Symbols: 2, Digest: "0123456789abcdef"})
		require.NoError(t, err)

		sample := registrySample(t, time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC))
		sample.Identity = identity
		require.NoError(t, registry.Register(sample))

		got, err := registry.Lookup(identity.Hash)
		require.NoError(t, err)
		require.False(t, got.DataVersionRegistered,
			"非登记形状的版本要显式 false，消费方据此拒绝复用")
	})

	t.Run("未登记查询是明确的 not registered", func(t *testing.T) {
		registry := NewMemoryIdentityRegistry()
		_, err := registry.Lookup(strings.Repeat("a", 64))
		require.ErrorIs(t, err, ErrIdentityNotRegistered)
		_, err = registry.Lookup("  ")
		require.ErrorIs(t, err, ErrMissingParameter)
	})
}

func TestFileIdentityRegistrySurvivesRestart(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, identityRecordFile)
	sample := registrySample(t, time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC))

	first, err := NewFileIdentityRegistry(dir)
	require.NoError(t, err)
	require.NoError(t, first.Register(sample))
	require.NoError(t, first.Close())

	// 重启 = 新进程打开同一目录：身份必须还在，且值不变。
	second, err := NewFileIdentityRegistry(dir)
	require.NoError(t, err)
	defer func() { require.NoError(t, second.Close()) }()

	got, err := second.Lookup(sample.Identity.Hash)
	require.NoError(t, err)
	require.Equal(t, sample, got)

	// 幂等登记不追加新行：重复 resolve 不会把索引撑成重复账。
	before, err := os.ReadFile(path)
	require.NoError(t, err)
	replay := sample
	replay.ResolvedAt = sample.ResolvedAt.Add(time.Hour)
	require.NoError(t, second.Register(replay))
	after, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, string(before), string(after), "同内容重复登记不得写第二行")

	// 冲突登记零写入：文件逐字节不变。
	conflict := sample
	conflict.Identity.Sampling.Rows = 99
	require.ErrorIs(t, second.Register(conflict), ErrIdentityMismatch)
	afterConflict, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, string(before), string(afterConflict))
}

func TestFileIdentityRegistryRejectsCorruptedIndex(t *testing.T) {
	t.Run("坏行即失败", func(t *testing.T) {
		dir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(dir, identityRecordFile), []byte("{not json}\n"), 0o644))
		_, err := NewFileIdentityRegistry(dir)
		require.Error(t, err)
		require.Contains(t, err.Error(), "第 1 行")
	})

	t.Run("同 hash 两条不同记录的索引不自洽", func(t *testing.T) {
		dir := t.TempDir()
		sample := registrySample(t, time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC))
		other := sample
		other.Identity.Sampling.Digest = "ffffffffffffffff"

		line := func(s RegisteredSnapshot) string {
			raw, err := json.Marshal(s)
			require.NoError(t, err)
			return string(raw) + "\n"
		}
		require.NoError(t, os.WriteFile(filepath.Join(dir, identityRecordFile),
			[]byte(line(sample)+line(other)), 0o644))

		_, err := NewFileIdentityRegistry(dir)
		require.ErrorIs(t, err, ErrIdentityMismatch)
	})
}

// ─── Aggregator 接线：身份在 resolve 时落定 ─────────────────────

func identityHarness(t *testing.T, registry IdentityRegistry) *harness {
	t.Helper()
	h := &harness{
		uni:   &fakeUniverse{symbols: []string{"600000.SH"}},
		cal:   &fakeCalendar{days: []time.Time{utcDay(2026, 10, 22), utcDay(2026, 10, 23)}},
		ver:   &fakeVersion{version: "1d:2026-10-22+n=2"},
		bars:  &fakeBars{bars: []market.OHLCV{dailyBar("600000.SH", utcDay(2026, 10, 22), 10)}},
		cache: NewCache(),
	}
	agg, err := New(Options{
		Bars:       h.bars,
		Universe:   h.uni,
		Calendar:   h.cal,
		Versions:   h.ver,
		Cache:      h.cache,
		Identities: registry,
		Now:        fixedClock(),
	})
	require.NoError(t, err)
	h.agg = agg
	return h
}

func TestResolve_RegistersSnapshotIdentity(t *testing.T) {
	h := identityHarness(t, NewMemoryIdentityRegistry())

	result, err := h.agg.Resolve(context.Background(), baseRequest())
	require.NoError(t, err)
	require.NotNil(t, result.Identity, "已登记 data_version ⇒ resolve 必须带回身份")

	registered, err := h.agg.RegisteredIdentity(result.Hash)
	require.NoError(t, err)
	require.Equal(t, *result.Identity, registered.Identity, "身份面必须返回 resolve 时的同一份身份")
	require.True(t, registered.DataVersionRegistered)
	require.True(t, registered.AsOf.Equal(baseRequest().AsOf), "可见上界要原样登记")
	require.True(t, registered.ResolvedAt.Equal(fixedClock()()),
		"登记时刻来自装配层时钟，不用墙钟")
	require.Equal(t, result.PITEligible, registered.PITEligible,
		"票池的 PIT 可还原性是本次解析的来源事实，必须原样登记")
}

// 未登记 data_version 的快照没有身份：resolve 仍按既有裁决成功，但身份面 404。
func TestResolve_UnregisteredDataVersionHasNoIdentity(t *testing.T) {
	h := identityHarness(t, NewMemoryIdentityRegistry())
	h.ver.version = ""

	result, err := h.agg.Resolve(context.Background(), baseRequest())
	require.NoError(t, err)
	require.Nil(t, result.Identity, "空 data_version 不是一种身份")

	_, err = h.agg.RegisteredIdentity(result.Hash)
	require.ErrorIs(t, err, ErrIdentityNotRegistered)
}

// 内容变 ⇒ 新 hash；旧 hash 的登记**保持旧值**（数据被订正后仍可回答「当时是哪一版」）。
func TestResolve_IdentityIsHistoricalFactAfterContentChange(t *testing.T) {
	h := identityHarness(t, NewMemoryIdentityRegistry())

	first, err := h.agg.Resolve(context.Background(), baseRequest())
	require.NoError(t, err)

	// 订正一行行情：改了收盘价，窗口 / 票池 / 频率都没变。
	h.bars.bars = []market.OHLCV{dailyBar("600000.SH", utcDay(2026, 10, 22), 11)}
	second, err := h.agg.Resolve(context.Background(), baseRequest())
	require.NoError(t, err)

	require.NotEqual(t, first.Hash, second.Hash, "内容变必须换 hash，否则两次取数不同却同名")
	require.NotEqual(t, first.Identity.Sampling.Digest, second.Identity.Sampling.Digest)
	require.NotEqual(t, first.Metadata.DataVersion, second.Metadata.DataVersion,
		"data_version 的内容指纹要能独立发现订正")

	old, err := h.agg.RegisteredIdentity(first.Hash)
	require.NoError(t, err)
	require.Equal(t, *first.Identity, old.Identity, "旧 hash 的登记仍是旧那一版，不被新内容改写")
	require.Equal(t, first.Metadata.DataVersion, old.Identity.DataVersion)

	fresh, err := h.agg.RegisteredIdentity(second.Hash)
	require.NoError(t, err)
	require.Equal(t, *second.Identity, fresh.Identity)
}

// 登记不成立 ⇒ resolve 必须失败：不许对外声称「这份 hash 有身份」。
func TestResolve_FailsClosedWhenRegistrationFails(t *testing.T) {
	h := identityHarness(t, failingIdentityRegistry{err: errors.New("disk full")})
	_, err := h.agg.Resolve(context.Background(), baseRequest())
	require.Error(t, err)
	require.Contains(t, err.Error(), "register dataset identity")
}

type failingIdentityRegistry struct{ err error }

func (f failingIdentityRegistry) Register(RegisteredSnapshot) error { return f.err }

func (f failingIdentityRegistry) Lookup(string) (RegisteredSnapshot, error) {
	return RegisteredSnapshot{}, ErrIdentityNotRegistered
}
